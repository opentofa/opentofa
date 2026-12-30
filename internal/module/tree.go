// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
)

// The kinds of the objects of Git that have the files.
const (
	kindTree = "tree"
	kindBlob = "blob"
)

// The modes of what a tree has.
const (
	modeTree      = "40000"
	modeSymlink   = "120000"
	modeSubmodule = "160000"
)

// entry is a file or a directory of a tree.
type entry struct{ mode, name, id string }

func parseTree(id string, body []byte) ([]entry, error) {
	size := len(id) / 2
	var entries []entry
	for len(body) > 0 {
		header, rest, ok := bytes.Cut(body, []byte{0})
		mode, name, spaced := bytes.Cut(header, []byte(" "))
		if !ok || !spaced || len(rest) < size {
			return nil, errors.New("this is not a tree of Git")
		}
		entries = append(entries, entry{strings.TrimLeft(string(mode), "0"), string(name), hex.EncodeToString(rest[:size])})
		body = rest[size:]
	}
	return entries, nil
}

// maxLinks is how many links lead to a file, as for Linux.
const maxLinks = 40

// node is a file, a directory or a link of a commit.
type node struct {
	entry
	// children are those of a directory, once read.
	children map[string]*node
}

// writing writes the files of a commit in a directory. A link is replaced by what
// it leads to: what is read later is always a file of the repository.
type writing struct {
	objects *objects
	to      *os.Root
	files   int
	size    int64
	// links is how many links may still be followed for the same file.
	links int
	// open holds the directories being written.
	open []*node
}

// writeTree writes the files of a tree in a new directory.
func writeTree(from *objects, tree, dir string, limit limits) (err error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	to, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, to.Close()) }()
	w := &writing{objects: from, to: to, files: limit.files, size: limit.size}
	return w.directory([]*node{{entry: entry{mode: modeTree, id: tree}}}, ".")
}

// load reads what a directory has.
func (w *writing) load(directory *node) error {
	if directory.children != nil {
		return nil
	}
	body, err := w.objects.readAs(kindTree, directory.id, w.size)
	if err != nil {
		return err
	}
	entries, err := parseTree(directory.id, body)
	if err != nil {
		return err
	}
	directory.children = map[string]*node{}
	for _, one := range entries {
		if one.name == "" || one.name == "." || one.name == ".." || strings.EqualFold(one.name, ".git") || strings.ContainsFunc(one.name, func(r rune) bool { return r == '/' || unicode.IsControl(r) }) {
			return fmt.Errorf("the repository has a file with the name %q", one.name)
		}
		if directory.children[one.name] != nil {
			return fmt.Errorf("the repository has two files with the name %q", one.name)
		}
		directory.children[one.name] = &node{entry: one}
	}
	return nil
}

// directory writes a directory, the last one of a list that has those above it.
func (w *writing) directory(above []*node, at string) error {
	directory := above[len(above)-1]
	if slices.Contains(w.open, directory) {
		return fmt.Errorf("the link %s leads to a directory that holds it", at)
	}
	w.open = append(w.open, directory)
	defer func() { w.open = w.open[:len(w.open)-1] }()
	if err := w.load(directory); err != nil {
		return err
	}
	for _, name := range sortedNames(directory.children) {
		child, under := directory.children[name], path.Join(at, name)
		if w.files--; w.files < 0 {
			return errors.New("the repository has too many files")
		}
		if child.mode == modeSubmodule {
			// It is another repository.
			continue
		}
		w.links = maxLinks
		place, err := w.follow(above, child)
		if err != nil {
			return fmt.Errorf("the link %s: %w", under, err)
		}
		if err := w.write(place, under); err != nil {
			return err
		}
	}
	return nil
}

func (w *writing) write(place []*node, at string) error {
	found := place[len(place)-1]
	if found.mode == modeTree {
		if err := w.to.Mkdir(at, 0o700); err != nil {
			return err
		}
		return w.directory(place, at)
	}
	if !strings.HasPrefix(found.mode, "100") {
		return fmt.Errorf("the repository has %s, whose mode is %q", at, found.mode)
	}
	body, err := w.objects.readAs(kindBlob, found.id, w.size)
	if err != nil {
		return err
	}
	w.size -= int64(len(body))
	file, err := w.to.OpenFile(at, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(body)
	return errors.Join(err, file.Close())
}

// follow returns what is at a place once the links are followed, after the
// directories above it. No link leaves the repository.
func (w *writing) follow(above []*node, found *node) ([]*node, error) {
	if found.mode != modeSymlink {
		return append(slices.Clone(above), found), nil
	}
	if w.links--; w.links < 0 {
		return nil, errors.New("it leads to too many others, or to itself")
	}
	body, err := w.objects.readAs(kindBlob, found.id, 4096)
	if err != nil {
		return nil, err
	}
	target := string(body)
	if strings.HasPrefix(target, "/") {
		return nil, fmt.Errorf("it leaves the repository, for %q", target)
	}
	place := slices.Clone(above)
	for part := range strings.SplitSeq(target, "/") {
		last := place[len(place)-1]
		switch {
		case last.mode != modeTree:
			return nil, fmt.Errorf("it leads to nothing: %q", target)
		case part == "" || part == ".":
			continue
		case part == "..":
			if len(place) == 1 {
				return nil, fmt.Errorf("it leaves the repository, for %q", target)
			}
			place = place[:len(place)-1]
			continue
		}
		if err := w.load(last); err != nil {
			return nil, err
		}
		next := last.children[part]
		if next == nil || next.mode == modeSubmodule {
			return nil, fmt.Errorf("it leads to nothing: %q", target)
		}
		if place, err = w.follow(place, next); err != nil {
			return nil, err
		}
	}
	return place, nil
}

func sortedNames(children map[string]*node) []string { return slices.Sorted(maps.Keys(children)) }
