// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Where the parameters are. The tests use other directories.
var (
	sysctlLive  = "/proc/sys"
	sysctlSaved = "/etc/sysctl.d"
)

// Sysctl is a parameter of the kernel: its value now, and the one it takes
// when the machine starts.
type Sysctl struct{}

// Key returns the attribute that identifies a parameter.
func (Sysctl) Key() string { return "name" }

// Arguments returns the arguments of a parameter.
func (Sysctl) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			parts := strings.FieldsFunc(value, func(r rune) bool { return r == '.' || r == '/' })
			if len(parts) < 2 || strings.ContainsAny(value, " =\n\t*") || strings.HasPrefix(value, "-") || slices.Contains(strings.Split(value, "/"), "..") {
				return "This is not the name of a parameter, such as net.ipv4.ip_forward."
			}
			return ""
		}},
		"value": {Required: true, Text: true, Attributes: []string{"value", "at_boot"}, Check: checkLine},
	}
}

// Object returns the parameter that the arguments describe.
func (Sysctl) Object(arguments map[string]string) *Object {
	value := oneSpace(arguments["value"])
	return &Object{Attributes: map[string]string{"name": arguments["name"], "value": value, "at_boot": value}}
}

// oneSpace separates the numbers of a value by one space.
func oneSpace(value string) string { return strings.Join(strings.Fields(value), " ") }

// sysctlPaths returns the file of the value of a parameter, and the one that
// sets it when the machine starts. Its name comes after those of the system.
func sysctlPaths(name string) (live, saved string) {
	path := name
	if !strings.Contains(name, "/") {
		path = strings.ReplaceAll(name, ".", "/")
	}
	return filepath.Join(sysctlLive, path), filepath.Join(sysctlSaved, "99-zz-tofa-"+strings.ReplaceAll(name, "/", ".")+".conf")
}

// Read returns the parameter with a name, nil when the kernel has none.
func (Sysctl) Read(root, name string) (*Object, error) {
	if err := running(root); err != nil {
		return nil, err
	}
	live, saved := sysctlPaths(name)
	value, err := os.ReadFile(live)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	atBoot, err := os.ReadFile(saved)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	_, after, _ := strings.Cut(string(atBoot), "=")
	return &Object{Attributes: map[string]string{"name": name, "value": oneSpace(string(value)), "at_boot": oneSpace(after)}}, nil
}

// Write changes the value now and for the next starts.
func (Sysctl) Write(root string, object *Object) error {
	if err := running(root); err != nil {
		return err
	}
	name, value := object.Attributes["name"], object.Attributes["value"]
	live, saved := sysctlPaths(name)
	// The kernel may refuse the value: nothing is saved then.
	if err := os.WriteFile(live, []byte(value), 0); err != nil {
		return err
	}
	if object.Attributes["at_boot"] == "" {
		return File{}.Delete(root, saved)
	}
	return writeSystemFile(root, saved, name+" = "+value+"\n")
}

// writeSystemFile writes a file that everyone can read.
func writeSystemFile(root, path, content string) error {
	return File{}.Write(root, File{}.Object(map[string]string{"path": path, "content": content}))
}

// Removable is always true: only the file that sets the value is removed.
func (Sysctl) Removable(bool) bool { return true }

// Delete lets the machine choose the value the next time it starts.
func (Sysctl) Delete(root, name string) error {
	_, saved := sysctlPaths(name)
	return File{}.Delete(root, saved)
}
