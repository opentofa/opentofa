// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Tree holds the files of a version of a repository.
type Tree struct {
	// Root names them, as github.com/org/modules@v1.2.3 does. The names of the
	// files start with it.
	Root string

	dir string
}

// List returns the names of the files of a directory, whose path is from the root.
func (t *Tree) List(dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(t.dir, dir))
	if err != nil {
		return nil, t.problem(dir, err)
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// Copy writes all the files of a directory of the tree, with those of its subdirectories, in
// another directory, which must not have any of them. The mode tells which ones are programs.
func (t *Tree) Copy(dir, to string) error {
	if _, err := os.Stat(filepath.Join(t.dir, dir)); err != nil {
		return t.problem(dir, err)
	}
	return CopyFiles(filepath.Join(t.dir, dir), to)
}

// CopyFiles copies the files of a directory and of its subdirectories in another one. The
// links and the directories of git and of tofa are left out, and no file is replaced.
func CopyFiles(from, to string) error {
	source, sourceErr := filepath.Abs(from)
	target, targetErr := filepath.Abs(to)
	if err := errors.Join(sourceErr, targetErr); err != nil {
		return err
	}
	if inside, err := filepath.Rel(source, target); err == nil && (inside == "." || filepath.IsLocal(inside)) {
		return fmt.Errorf("%s is in %s: it would be copied in itself", to, from)
	}
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		there := filepath.Join(to, name)
		switch {
		case entry.IsDir() && (entry.Name() == ".git" || entry.Name() == ".tofa"):
			return filepath.SkipDir
		case entry.IsDir():
			return os.MkdirAll(there, 0o750)
		case !entry.Type().IsRegular():
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if info.Mode()&0o100 != 0 {
			mode = 0o755
		}
		file, err := os.OpenFile(there, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, err = file.Write(content)
		return errors.Join(err, file.Close())
	})
}

// Read returns what a file holds.
func (t *Tree) Read(path string) ([]byte, error) {
	content, err := os.ReadFile(filepath.Join(t.dir, path))
	if err != nil {
		return nil, t.problem(path, err)
	}
	return content, nil
}

// problem names a file by its place in the repository, not in the cache.
func (t *Tree) problem(path string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s has no %s", t.Root, path)
	}
	var detail *os.PathError
	if errors.As(err, &detail) {
		err = detail.Err
	}
	return fmt.Errorf("%s: %w", filepath.Join(t.Root, path), err)
}

// Names of what the cache has for a version: the files, and the objects of Git
// that are signed.
const (
	cacheName  = "modules"
	filesName  = "files"
	commitName = "commit"
	tagName    = "tag"
)

// repositoryDir returns the directory of a repository in the cache. No repository
// has an @ in its name: it is not the directory of another one.
func repositoryDir(cache, repository string) string { return filepath.Join(cache, repository+"@") }

func versionDir(cache string, lock *registry.ModuleLock) string {
	return filepath.Join(repositoryDir(cache, lock.Repository), url.PathEscape(lock.Ref), lock.Commit)
}

// find returns the lock of what a source asks for, nil when there is none.
func find(locks []*registry.ModuleLock, source *Source) (*registry.ModuleLock, error) {
	for _, lock := range locks {
		if lock.Repository != source.Repository || source.Ref != "" && source.Ref != lock.Ref || source.Ref == "" && !slices.Contains(lock.Constraints, source.Constraint.String()) {
			continue
		}
		// They are also the names of directories.
		if !refPattern.MatchString(lock.Ref) || !commitID.MatchString(lock.Commit) || source.Ref == "" && !source.Constraint.Allows(versionOf(lock.Ref)) {
			return nil, fmt.Errorf("%s has %q and the commit %q for it: they do not fit. Remove this module from the file and run tofa init", registry.LockFile, lock.Ref, lock.Commit)
		}
		return lock, nil
	}
	return nil, nil
}

// versionOf returns the version that a tag names, such as v1.2.3 or 1.2.3.
func versionOf(tag string) string { return strings.TrimPrefix(tag, "v") }

func treeOf(cache string, lock *registry.ModuleLock) *Tree {
	return &Tree{Root: lock.Repository + "@" + url.PathEscape(lock.Ref), dir: filepath.Join(versionDir(cache, lock), filesName)}
}

// errNotHere tells that a version is not in the cache as it was locked.
type errNotHere struct{ text string }

func (e *errNotHere) Error() string { return e.text }

// check checks what the cache has for a version: its files are those of the lock,
// and its signature is from a key that is trusted now.
func check(cache string, lock *registry.ModuleLock, trusted []Trust) (*Tree, registry.Signer, error) {
	dir := versionDir(cache, lock)
	none := registry.Signer{}
	hash, err := registry.HashPackage(filepath.Join(dir, filesName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, none, &errNotHere{"it is not installed on this computer: run tofa init"}
	}
	if err != nil {
		return nil, none, err
	}
	changed := &errNotHere{fmt.Sprintf("its files, in %s, are not those of %s: they were changed. Run tofa init, which gets them again", dir, registry.LockFile)}
	if hash != lock.Hash {
		return nil, none, changed
	}
	commitBody, err := os.ReadFile(filepath.Join(dir, commitName))
	if err != nil {
		return nil, none, changed
	}
	tagBody, err := os.ReadFile(filepath.Join(dir, tagName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, none, changed
	}
	found, err := prove(lock.Ref, lock.Commit, commitBody, tagBody)
	if err != nil {
		return nil, none, changed
	}
	signer, err := found.signer(lock.Repository, trusted)
	var unproven *errUnproven
	if lock.Unsigned && errors.As(err, &unproven) {
		err = nil
	}
	return treeOf(cache, lock), signer, err
}

// Installed finds the modules of a configuration that are installed, without any
// network. It is not for several goroutines at once.
type Installed struct {
	dir    string
	locks  []*registry.ModuleLock
	read   bool
	opened map[*registry.ModuleLock]*Tree
}

// NewInstalled returns the modules of the configuration of a directory.
func NewInstalled(dir string) *Installed {
	return &Installed{dir: dir, opened: map[*registry.ModuleLock]*Tree{}}
}

// Open returns the files of the version that a source asks for, once checked.
func (i *Installed) Open(source *Source, trusted []Trust) (*Tree, error) {
	if !i.read {
		locked, err := registry.ReadLocked(i.dir)
		if err != nil {
			return nil, err
		}
		i.locks, i.read = locked.Modules, true
	}
	lock, err := find(i.locks, source)
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return nil, errors.New("it is not installed: run tofa init")
	}
	if tree := i.opened[lock]; tree != nil {
		return tree, nil
	}
	cache, err := registry.CacheDir(cacheName)
	if err != nil {
		return nil, err
	}
	tree, _, err := check(cache, lock, trusted)
	if err != nil {
		return nil, err
	}
	i.opened[lock] = tree
	return tree, nil
}
