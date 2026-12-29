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
	"strings"
	"syscall"
)

const (
	defaultMode = "0644"
	secretMode  = "0600"
)

var validMode = regexp.MustCompile(`^0[0-7]{3}$`)

// File is a regular file with a content and permissions. An existing file
// keeps its owner and its group when they are not declared.
type File struct{}

// checkPath checks the path of what a resource manages.
func checkPath(value string) string {
	if !filepath.IsAbs(value) || filepath.Clean(value) != value || value == "/" {
		return "The path is absolute, without . or .. and without a final slash."
	}
	return ""
}

func checkMode(value string) string {
	if !validMode.MatchString(value) {
		return `The mode is written in octal, as in "0644".`
	}
	return ""
}

// Key returns the attribute that identifies a file.
func (File) Key() string { return "path" }

// Arguments returns the arguments of a file.
func (File) Arguments() map[string]Argument {
	arguments := ownership()
	arguments["path"] = Argument{Required: true, Check: checkPath}
	arguments["content"] = Argument{Required: true, Secret: true, Content: true, Text: true}
	arguments["mode"] = Argument{Check: checkMode, WithSecret: secretMode}
	arguments["validate"] = Argument{Option: true, Check: func(value string) string {
		if !strings.Contains(value, "%s") {
			return "The command has %s in place of the path of the file to check."
		}
		return ""
	}}
	return arguments
}

// Object returns the file that the arguments describe.
func (File) Object(arguments map[string]string) *Object {
	mode := arguments["mode"]
	if mode == "" {
		mode = defaultMode
	}
	return &Object{
		Attributes: copySet(arguments, map[string]string{"path": arguments["path"], "mode": mode}, "owner", "group"),
		Content:    []byte(arguments["content"]),
		Options:    copySet(arguments, map[string]string{}, "validate"),
	}
}

// Read returns the file at a path, nil when there is none.
func (File) Read(root, path string) (*Object, error) {
	target := filepath.Join(root, path)
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s exists and is not a regular file", target)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		return nil, err
	}
	attributes, err := withOwner(root, info, map[string]string{"path": path, "mode": octal(info.Mode())})
	return &Object{Attributes: attributes, Content: content}, err
}

// Write replaces the file at once: a reader sees the old content or the new
// one, never a part of it.
func (File) Write(root string, object *Object) error {
	return replaceFile(root, object, func(file *os.File) error {
		_, err := file.Write(object.Content)
		return err
	})
}

// replaceFile fills a new file and puts it in place of the one of an object.
func replaceFile(root string, object *Object, fill func(*os.File) error) (err error) {
	path := filepath.Join(root, object.Attributes["path"])
	mode, err := strconv.ParseUint(object.Attributes["mode"], 8, 32)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".tofa-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = temporary.Close()
			_ = os.Remove(temporary.Name())
		}
	}()
	if err = fill(temporary); err != nil {
		return err
	}
	if err = keepOwner(path, temporary); err != nil {
		return err
	}
	if err = chown(root, object.Attributes, temporary.Chown); err != nil {
		return err
	}
	if err = temporary.Chmod(fs.FileMode(mode)); err != nil {
		return err
	}
	if err = temporary.Sync(); err != nil {
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if validate := object.Options["validate"]; validate != "" {
		inside := filepath.Join(filepath.Dir(object.Attributes["path"]), filepath.Base(temporary.Name()))
		if _, err = output(root, "sh", "-c", strings.ReplaceAll(validate, "%s", quote(inside))); err != nil {
			return fmt.Errorf("the new file is refused and %s did not change: %w", object.Attributes["path"], err)
		}
	}
	return os.Rename(temporary.Name(), path)
}

// quote writes a text as one word of a shell.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// Removable is always true: a managed file goes away with its declaration.
func (File) Removable(bool) bool { return true }

// Delete removes the file at a path.
func (File) Delete(root, path string) error {
	if err := os.Remove(filepath.Join(root, path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// keepOwner gives a new file the owner and the group of the one it replaces.
func keepOwner(path string, file *os.File) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	created, err := file.Stat()
	if err != nil {
		return err
	}
	old, ok := info.Sys().(*syscall.Stat_t)
	current, currentOK := created.Sys().(*syscall.Stat_t)
	if !ok || !currentOK || old.Uid == current.Uid && old.Gid == current.Gid {
		return nil
	}
	return file.Chown(int(old.Uid), int(old.Gid))
}

// octal writes the permissions of a file with its special bits, as chmod
// reads them.
func octal(mode fs.FileMode) string {
	bits := uint32(mode.Perm())
	for flag, bit := range map[fs.FileMode]uint32{fs.ModeSetuid: 0o4000, fs.ModeSetgid: 0o2000, fs.ModeSticky: 0o1000} {
		if mode&flag != 0 {
			bits |= bit
		}
	}
	return fmt.Sprintf("%04o", bits)
}
