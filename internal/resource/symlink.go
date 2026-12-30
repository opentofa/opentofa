// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Symlink is a symbolic link.
type Symlink struct{}

// Key returns the attribute that identifies a link.
func (Symlink) Key() string { return "path" }

// Arguments returns the arguments of a link.
func (Symlink) Arguments() map[string]Argument {
	return map[string]Argument{"path": {Required: true, Check: checkPath}, "target": {Required: true, Text: true, Check: checkLine}}
}

// Object returns the link that the arguments describe.
func (Symlink) Object(arguments map[string]string) *Object { return declared(arguments) }

// Read returns the link at a path, nil when there is none.
func (Symlink) Read(root, path string) (*Object, error) {
	link := filepath.Join(root, path)
	directory, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	info, err := directory.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s exists and is not a symbolic link", link)
	}
	target, err := directory.Readlink(name)
	return &Object{Attributes: map[string]string{"path": path, "target": target}}, err
}

// Write makes the link, or replaces it at once.
func (Symlink) Write(root string, object *Object) error {
	directory, name, err := place(root, object.Attributes["path"])
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	temporary := filepath.Join(filepath.Dir(name), ".tofa-"+rand.Text())
	if err := directory.Symlink(object.Attributes["target"], temporary); err != nil {
		return err
	}
	if err := directory.Rename(temporary, name); err != nil {
		return errors.Join(err, directory.Remove(temporary))
	}
	return nil
}

// Removable is always true, as for a file.
func (Symlink) Removable(bool) bool { return true }

// Delete removes the link, not its target.
func (Symlink) Delete(root, path string) error { return File{}.Delete(root, path) }

func checkLine(value string) string {
	if value == "" || strings.ContainsAny(value, "\n\r\x00") {
		return "The value is one line."
	}
	return ""
}
