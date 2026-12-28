// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package resource holds the types of resources and what they do on the
// machine they run on.
package resource

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
)

// Object is the state of a resource, desired or found on a machine.
type Object struct {
	Attributes map[string]string
	Content    []byte
}

// Digest is the SHA-256 sum of the content.
func (o *Object) Digest() string {
	sum := sha256.Sum256(o.Content)
	return hex.EncodeToString(sum[:])
}

// Equal tells whether two objects are the same; nil is an absent object.
func (o *Object) Equal(other *Object) bool {
	if o == nil || other == nil {
		return o == other
	}
	return maps.Equal(o.Attributes, other.Attributes) && bytes.Equal(o.Content, other.Content)
}

// Argument is an argument of a type of resource. All are strings.
type Argument struct {
	Required bool
	// Check returns what is wrong with a value, or an empty string.
	Check func(value string) string
}

// Type is a type of resource. Its operations act under a root directory, /
// for the running system.
type Type interface {
	// Key is the attribute that identifies an object on a machine.
	Key() string
	Arguments() map[string]Argument
	// Object returns the object that valid arguments describe.
	Object(arguments map[string]string) *Object
	// Read returns the object found on the machine, nil when it is absent.
	Read(root, key string) (*Object, error)
	// Write creates or updates the object.
	Write(root string, object *Object) error
	// Delete removes the object, which may be absent.
	Delete(root, key string) error
}

var types = map[string]Type{"file": File{}}

// Lookup returns a type of resource by name.
func Lookup(name string) (Type, bool) {
	t, ok := types[name]
	return t, ok
}

// Types returns the names of the types of resources, sorted.
func Types() []string { return slices.Sorted(maps.Keys(types)) }
