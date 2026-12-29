// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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
	info, err := os.Lstat(link)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s exists and is not a symbolic link", link)
	}
	target, err := os.Readlink(link)
	return &Object{Attributes: map[string]string{"path": path, "target": target}}, err
}

// Write makes the link, or replaces it at once.
func (Symlink) Write(root string, object *Object) error {
	path := filepath.Join(root, object.Attributes["path"])
	temporary := filepath.Join(filepath.Dir(path), ".tofa-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := os.Symlink(object.Attributes["target"], temporary); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return errors.Join(err, os.Remove(temporary))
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
