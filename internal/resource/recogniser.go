// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

// Erases is the attribute of an object that was found and that a write would erase:
// what it holds, in a few words. The plan always shows it.
const Erases = "erases"

// Loses tells what a write would erase, empty for nothing.
func (o *Object) Loses() string {
	if o == nil {
		return ""
	}
	return o.Attributes[Erases]
}

// Recogniser is a type whose objects are told apart by what was recorded when they were
// made, and that looks at a machine differently as its arguments tell.
type Recogniser interface {
	Type
	// ReadKnown returns an object like Read. Wanted is the declared object, nil when it
	// is not known, and known holds the attributes that the state has, if any.
	ReadKnown(root, key string, wanted *Object, known map[string]string) (*Object, error)
	// WriteKnown writes the object and returns what recognises it from then on. Known only
	// has what the object needs of another one.
	WriteKnown(root string, object *Object, known map[string]string) (made map[string]string, err error)
}

// Dependent is a type whose objects are made on one of another type, that tofa made on
// the same machine.
type Dependent interface {
	Recogniser
	// Needs returns the name of the other type, and the argument that has the key of its
	// object. Known then has all that the state has of it: see NeededName.
	Needs() (typeName, argument string)
}

// NeededName returns the name, among what is known of an object, of an attribute of the
// one that it needs.
func NeededName(typeName, attribute string) string { return typeName + "." + attribute }
