// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"time"
)

var errLiveSystem = errors.New("the machine runs the live system, in memory: only a disk and a system are managed there, and all the rest would be lost. " +
	"Declare the system of this host, or start the installed one")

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

// Successor is a type whose object is the system that its machine is to run. Another
// system, which the machine runs first, only makes it: the machine then restarts, and is
// reached again with the keys of the new one.
type Successor interface {
	Dependent
	// Runs tells whether the machine runs the system that has these attributes.
	Runs(attributes map[string]string) bool
	// HostKeys returns the fingerprints of the keys that its SSH server shows.
	HostKeys(attributes map[string]string) []string
	// RestartTime is how long the machine may take to run it, as its options tell.
	RestartTime(options map[string]string) time.Duration
	// Restart has the machine restart to run the system that is known, soon after it
	// returns. Only the system that made it does so.
	Restart(root string, known map[string]string) error
}

// Preparer is a type that is managed on the system that makes another one.
type Preparer interface{ PreparesSystem() }

// CheckLasting refuses what is not a Preparer on the live system: it would only be in memory,
// and lost at the next start.
func CheckLasting(root string, kind any) error {
	if _, prepares := kind.(Preparer); prepares || root != "/" {
		return nil
	}
	live, err := onLiveSystem()
	if err != nil {
		return err
	}
	if live {
		return errLiveSystem
	}
	return nil
}
