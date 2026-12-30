// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// A directory can give its group to what is made in it, or keep the files of
// each user from the others.
var validDirectoryMode = regexp.MustCompile(`^[0-3][0-7]{3}$`)

// Directory is a directory and its permissions, without what it holds.
type Directory struct{}

// Key returns the attribute that identifies a directory.
func (Directory) Key() string { return "path" }

// Arguments returns the arguments of a directory.
func (Directory) Arguments() map[string]Argument {
	arguments := ownership()
	arguments["path"] = Argument{Required: true, Check: checkPath}
	arguments["mode"] = Argument{Check: func(value string) string {
		if !validDirectoryMode.MatchString(value) {
			return `The mode of a directory is written in octal, as in "0755" or "2750".`
		}
		return ""
	}}
	return arguments
}

// Object returns the directory that the arguments describe.
func (Directory) Object(arguments map[string]string) *Object {
	attributes := copySet(arguments, map[string]string{"mode": "0755"}, "path", "mode", "owner", "group")
	return &Object{Attributes: attributes}
}

// Read returns the directory at a path, nil when there is none.
func (Directory) Read(root, path string) (*Object, error) {
	target := filepath.Join(root, path)
	parent, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	info, err := parent.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s exists and is not a directory", target)
	}
	attributes, err := withOwner(root, info, map[string]string{"path": path, "mode": octal(info.Mode())})
	return &Object{Attributes: attributes}, err
}

// Write makes the directory, whose parent must exist, or changes its owner
// and its permissions.
func (Directory) Write(root string, object *Object) error {
	mode, err := parseMode(object.Attributes["mode"])
	if err != nil {
		return err
	}
	parent, name, err := place(root, object.Attributes["path"])
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	// Nobody else enters before it has its owner.
	if err := parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	directory, err := parent.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	if err := chown(root, object.Attributes, directory.Chown); err != nil {
		return err
	}
	return directory.Chmod(mode)
}

// Removable tells that a directory that was already there is kept.
func (Directory) Removable(adopted bool) bool { return !adopted }

// Delete removes the directory when it is empty.
func (Directory) Delete(root, path string) error {
	parent, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	err = parent.Remove(name)
	if errors.Is(err, syscall.ENOTEMPTY) {
		return fmt.Errorf("%s is not empty: nothing was done", path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// parseMode reads the permissions that octal writes.
func parseMode(text string) (fs.FileMode, error) {
	bits, err := strconv.ParseUint(text, 8, 32)
	mode := fs.FileMode(bits & 0o777)
	for flag, bit := range map[fs.FileMode]uint64{fs.ModeSetuid: 0o4000, fs.ModeSetgid: 0o2000, fs.ModeSticky: 0o1000} {
		if bits&bit != 0 {
			mode |= flag
		}
	}
	return mode, err
}
