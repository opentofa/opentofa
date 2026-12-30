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

// Object is the state of a resource, desired or found on a machine. A desired
// one only has the attributes that are declared, and a nil content when it is
// not declared.
type Object struct {
	Attributes map[string]string
	Content    []byte
	// Brought holds the versions, by name, of the packages that came with this
	// one. Content then has their files too.
	Brought map[string]string `json:",omitempty"`
	// Options tell how to write or delete the object. They cannot be read on
	// the machine, and are not compared.
	Options map[string]string `json:",omitempty"`
}

// Digest is the SHA-256 sum of the content, empty when there is none.
func (o *Object) Digest() string {
	if o.Content == nil {
		return ""
	}
	sum := sha256.Sum256(o.Content)
	return hex.EncodeToString(sum[:])
}

// Equal tells whether two objects are the same; nil is an absent object.
func (o *Object) Equal(other *Object) bool {
	if o == nil || other == nil {
		return o == other
	}
	return maps.Equal(o.Attributes, other.Attributes) && maps.Equal(o.Brought, other.Brought) && bytes.Equal(o.Content, other.Content)
}

// Satisfies tells whether an object has all that is declared.
func (o *Object) Satisfies(desired *Object) bool {
	if o == nil || desired.Content != nil && !bytes.Equal(o.Content, desired.Content) {
		return false
	}
	for name, value := range desired.Attributes {
		if o.Attributes[name] != value {
			return false
		}
	}
	return true
}

// Argument is an argument of a type of resource. All are strings.
type Argument struct {
	Required bool
	// Secret tells that the value may be sensitive: it is never shown then.
	Secret bool
	// WithSecret is the value of an argument that is not set, once a secret one
	// of the same resource is sensitive.
	WithSecret string
	// List tells that the value is a list of strings, whose order does not
	// matter: they are sorted and separated by commas.
	List bool
	// OneOf is the name of another argument: one of the two is set, not both.
	OneOf string
	// Attributes holds the names of the attributes of the object that the value
	// gives. Without any, the value gives the one with the name of the argument.
	Attributes []string
	// Content tells that the value gives the content of the object.
	Content bool
	// Text tells that the value is a free text that is read on the machine: a part
	// of it can be ignored.
	Text bool
	// Option tells that the value gives an option of the object, with the name of
	// the argument.
	Option bool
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
	// Removable tells whether the object is deleted from the machine once it
	// is no longer declared; adopted, when it was there before it was managed.
	Removable(adopted bool) bool
	// Delete removes the object, which may be absent.
	Delete(root, key string) error
}

// Custom is a type whose removal depends on how the object was declared.
type Custom interface {
	Type
	// CanDelete tells whether the options allow to delete the object.
	CanDelete(options map[string]string) bool
	// DeleteWith deletes the object with a key as its options tell.
	DeleteWith(root, key string, options map[string]string) error
}

// Comparer is a type that compares texts of the machine to read an object.
type Comparer interface {
	Type
	// ReadErasing returns an object like Read, once erase has removed from these
	// texts what makes no difference.
	ReadErasing(root, key string, erase func(string) string) (*Object, error)
}

// Bringer is a type whose objects bring others that are not declared.
type Bringer interface {
	Type
	// ReadWith returns an object with those of a list it brought that are
	// still there.
	ReadWith(root, key string, brought []string) (*Object, error)
	// Installed returns the versions of all the objects of a machine.
	Installed(root string) (map[string]string, error)
	// Prune removes, from a list, what nothing needs any more, as the options of
	// the object that brought it tell. It returns what is still there.
	Prune(root string, brought []string, options map[string]string) (map[string]string, error)
}

// declared returns an object with the arguments that are set.
func declared(arguments map[string]string) *Object {
	return &Object{Attributes: maps.Clone(arguments)}
}

var types = map[string]Type{
	"archive":            Archive{},
	"authorized_key":     AuthorizedKey{},
	"check":              Check{},
	"command":            Shell{},
	"cron":               Cron{},
	"directory":          Directory{},
	"disk":               Disk{},
	"download":           Download{},
	"file":               File{},
	"group":              Group{},
	"hostname":           Hostname{},
	"mount":              Mount{},
	"nftables":           Nftables{},
	"package":            Package{},
	"package_repository": Repository{},
	"service":            Service{},
	"symlink":            Symlink{},
	"sysctl":             Sysctl{},
	"system":             System{},
	"user":               User{},
}

// Restorable tells whether what is read of an object is enough to put it back.
func Restorable(name string) bool {
	switch name {
	case "authorized_key", "cron", "file", "hostname", "nftables", "service", "symlink", "sysctl":
		return true
	}
	return false
}

// Lookup returns a type of resource by name.
func Lookup(name string) (Type, bool) {
	t, ok := types[name]
	return t, ok
}

// Types returns the names of the types of resources, sorted.
func Types() []string { return slices.Sorted(maps.Keys(types)) }
