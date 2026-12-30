// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62})(\.[a-z0-9-]{1,63})*$`)

// Hostname is the name of the machine. There is only one.
type Hostname struct{}

// Key returns the attribute that identifies the name: it is always the one
// that the machine keeps.
func (Hostname) Key() string { return "kind" }

// Arguments returns the arguments of the name.
func (Hostname) Arguments() map[string]Argument {
	return map[string]Argument{"name": {Required: true, Text: true, Check: func(value string) string {
		if !validHostname.MatchString(value) || strings.HasSuffix(value, "-") || len(value) > 64 {
			return "This is not the name of a machine: it has lowercase letters, digits, - and dots."
		}
		return ""
	}}}
}

// Object returns the name that the arguments describe.
func (Hostname) Object(arguments map[string]string) *Object {
	return &Object{Attributes: map[string]string{"kind": "static", "name": arguments["name"]}}
}

// Read returns the name of the machine, nil when it has none.
func (Hostname) Read(root, kind string) (*Object, error) {
	text, err := os.ReadFile(filepath.Join(root, "etc", "hostname"))
	name := strings.TrimSpace(string(text))
	if errors.Is(err, fs.ErrNotExist) || err == nil && name == "" {
		return nil, nil
	}
	return &Object{Attributes: map[string]string{"kind": kind, "name": name}}, err
}

// Write changes the name, without a restart.
func (Hostname) Write(root string, object *Object) error {
	name := object.Attributes["name"]
	if root != "/" {
		return writeSystemFile(root, "/etc/hostname", name+"\n")
	}
	_, err := output(root, "hostnamectl", "set-hostname", "--", name)
	return err
}

// Removable is always false: a machine keeps a name.
func (Hostname) Removable(bool) bool { return false }

// Delete is not possible.
func (Hostname) Delete(string, string) error {
	return errors.New("the name of a machine cannot be deleted")
}
