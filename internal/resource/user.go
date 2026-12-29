// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"slices"
	"strings"
)

// User is an account. It has no password: it is used by a service, or with a
// key.
type User struct{}

// Key returns the attribute that identifies a user.
func (User) Key() string { return "name" }

// Arguments returns the arguments of a user.
func (User) Arguments() map[string]Argument {
	return map[string]Argument{
		"name":        {Required: true, Check: checkName},
		"uid":         {Check: checkNumber},
		"group":       {Check: checkName},
		"groups":      {List: true},
		"home":        {Check: checkPath},
		"shell":       {Check: checkPath},
		"create_home": {Option: true, Check: checkBoolean},
		"system":      {Option: true, Check: checkBoolean},
		"comment": {Text: true, Check: func(value string) string {
			if strings.ContainsAny(value, ":\n") {
				return "A comment is one line without a colon."
			}
			return ""
		}},
	}
}

// Object returns the user that the arguments describe.
func (User) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: copySet(arguments, map[string]string{}, "name", "uid", "group", "groups", "home", "shell", "comment"),
		Options:    copySet(arguments, map[string]string{}, "create_home", "system"),
	}
}

// Read returns the user with a name, nil when there is none.
func (User) Read(root, name string) (*Object, error) {
	fields, err := getent(root, "passwd", name)
	if err != nil || len(fields) < 7 {
		return nil, err
	}
	list, err := output(root, "getent", "group")
	if err != nil {
		return nil, err
	}
	primary := fields[3]
	var groups []string
	for line := range strings.Lines(list) {
		group := strings.Split(strings.TrimSpace(line), ":")
		switch {
		case len(group) < 4:
		case group[2] == fields[3]:
			primary = group[0]
		case slices.Contains(strings.Split(group[3], ","), name):
			groups = append(groups, group[0])
		}
	}
	slices.Sort(groups)
	return &Object{Attributes: map[string]string{
		"name": name, "uid": fields[2], "group": primary, "groups": strings.Join(groups, ","),
		"comment": fields[4], "home": fields[5], "shell": fields[6],
	}}, nil
}

// Write makes the user, or changes it. An existing home is not moved.
func (u User) Write(root string, object *Object) error {
	name := object.Attributes["name"]
	existing, err := u.Read(root, name)
	if err != nil {
		return err
	}
	var arguments []string
	for _, option := range []struct{ attribute, flag string }{
		{"uid", "--uid"}, {"group", "--gid"}, {"groups", "--groups"}, {"home", "--home"}, {"shell", "--shell"}, {"comment", "--comment"},
	} {
		value, set := object.Attributes[option.attribute]
		if set && (existing == nil || existing.Attributes[option.attribute] != value) {
			arguments = append(arguments, option.flag, value)
		}
	}
	if existing != nil {
		if len(arguments) == 0 {
			return nil
		}
		_, err = output(root, "usermod", append(arguments, name)...)
		return err
	}
	system := object.Options["system"] == "true"
	if system {
		arguments = append(arguments, "--system")
	}
	if home, set := object.Options["create_home"]; home == "true" || !set && !system {
		arguments = append(arguments, "--create-home")
	} else {
		arguments = append(arguments, "--no-create-home")
	}
	_, err = output(root, "useradd", append(arguments, name)...)
	return err
}

// Removable tells that a user that was already there is kept.
func (User) Removable(adopted bool) bool { return !adopted }

// Delete removes the user. Its home stays.
func (u User) Delete(root, name string) error {
	if existing, err := u.Read(root, name); err != nil || existing == nil {
		return err
	}
	_, err := output(root, "userdel", name)
	return err
}
