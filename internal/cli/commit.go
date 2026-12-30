// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// longestFile is how much is read of a file of a repository.
const longestFile = 32 << 20

var (
	commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	branchPattern = regexp.MustCompile(`^refs/[^\x00-\x20\x7f]+$`)
)

// commitOf returns the commit that the working tree of a directory is at, empty when it is
// in no repository or when this cannot be told. It reads the files of the repository and
// runs nothing: git itself runs what the configuration of a repository names.
func commitOf(dir string) string {
	directory, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		repository, err := repositoryAt(directory)
		if err == nil {
			return headOf(repository)
		}
		parent := filepath.Dir(directory)
		if !errors.Is(err, fs.ErrNotExist) || parent == directory {
			return ""
		}
		directory = parent
	}
}

// repositoryAt returns the directory of the repository whose working tree is at a
// directory. The one of a worktree, or of a submodule, is elsewhere.
func repositoryAt(directory string) (string, error) {
	path := filepath.Join(directory, ".git")
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return path, err
	}
	text, err := firstLine(path)
	if err != nil {
		return "", err
	}
	elsewhere, ok := strings.CutPrefix(text, "gitdir: ")
	if !ok {
		return "", errors.New("this is not a repository")
	}
	return against(directory, elsewhere), nil
}

func against(directory, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(directory, path)
}

func headOf(repository string) string {
	head, err := firstLine(filepath.Join(repository, "HEAD"))
	if err != nil {
		return ""
	}
	name, isBranch := strings.CutPrefix(head, "ref: ")
	if !isBranch {
		return onlyCommit(head)
	}
	if !branchPattern.MatchString(name) || !filepath.IsLocal(name) {
		return ""
	}
	// The branches of a worktree are those of its repository.
	places := []string{repository}
	if common, err := firstLine(filepath.Join(repository, "commondir")); err == nil {
		places = append(places, against(repository, common))
	}
	for _, place := range places {
		if text, err := firstLine(filepath.Join(place, name)); err == nil {
			return onlyCommit(text)
		}
	}
	for _, place := range places {
		packed, err := readSome(filepath.Join(place, "packed-refs"))
		if err != nil {
			continue
		}
		for line := range strings.Lines(packed) {
			if commit, branch, _ := strings.Cut(strings.TrimSpace(line), " "); branch == name {
				return onlyCommit(commit)
			}
		}
	}
	return ""
}

func onlyCommit(text string) string {
	if commitPattern.MatchString(text) {
		return text
	}
	return ""
}

func firstLine(path string) (string, error) {
	text, err := readSome(path)
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line), err
}

// readSome returns the start of a regular file: another one could never end.
func readSome(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("this is not a file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	text, err := io.ReadAll(io.LimitReader(file, longestFile))
	return string(text), errors.Join(err, file.Close())
}
