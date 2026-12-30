// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"regexp"
	"strconv"
)

var validName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

func checkName(value string) string {
	if !validName.MatchString(value) {
		return "The name of an account has lowercase letters, digits, - and _, and starts with a letter."
	}
	return ""
}

func checkNumber(value string) string {
	if _, err := strconv.ParseUint(value, 10, 31); err != nil {
		return "The value is a whole number."
	}
	return ""
}

// Group is a group of users, without its members.
type Group struct{}

// Key returns the attribute that identifies a group.
func (Group) Key() string { return "name" }

// Arguments returns the arguments of a group.
func (Group) Arguments() map[string]Argument {
	return map[string]Argument{
		"name":   {Required: true, Check: checkName},
		"gid":    {Check: checkNumber},
		"system": {Option: true, Check: checkBoolean},
	}
}

// Object returns the group that the arguments describe.
func (Group) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: copySet(arguments, map[string]string{}, "name", "gid"),
		Options:    copySet(arguments, map[string]string{}, "system"),
	}
}

// Read returns the group with a name, nil when there is none.
func (Group) Read(root, name string) (*Object, error) {
	fields, err := getent(root, "group", name)
	if err != nil || len(fields) < 3 {
		return nil, err
	}
	return &Object{Attributes: map[string]string{"name": name, "gid": fields[2]}}, nil
}

// Write makes the group, or changes its number.
func (g Group) Write(root string, object *Object) error {
	name := object.Attributes["name"]
	existing, err := g.Read(root, name)
	if err != nil {
		return err
	}
	var arguments []string
	if gid := object.Attributes["gid"]; gid != "" {
		arguments = append(arguments, "--gid", gid)
	}
	command := "groupmod"
	if existing == nil {
		command = "groupadd"
		if object.Options["system"] == "true" {
			arguments = append(arguments, "--system")
		}
	}
	_, err = output(root, command, append(arguments, name)...)
	return err
}

// Removable tells that a group that was already there is kept.
func (Group) Removable(adopted bool) bool { return !adopted }

// Delete removes the group. It may have gone away with its user.
func (g Group) Delete(root, name string) error {
	if existing, err := g.Read(root, name); err != nil || existing == nil {
		return err
	}
	_, err := output(root, "groupdel", name)
	return err
}
