// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

// Recogniser is a type whose objects are told apart by what was recorded when they were
// made, and that looks at a machine differently as its arguments tell.
type Recogniser interface {
	Type
	// ReadKnown returns an object like Read. Wanted is the declared object, nil when it
	// is not known, and known holds the attributes that the state has, if any.
	ReadKnown(root, key string, wanted *Object, known map[string]string) (*Object, error)
	// WriteKnown writes the object and returns what recognises it from then on.
	WriteKnown(root string, object *Object) (known map[string]string, err error)
}
