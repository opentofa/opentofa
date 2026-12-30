// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"maps"
	"slices"
)

// Kept is what some arguments give to an object, and that stays as it is once
// the object exists. The nil value keeps nothing.
type Kept struct {
	kind       Type
	arguments  map[string]Argument
	names      []string
	attributes map[string]bool
	content    bool
}

// attributes returns the names of the attributes that an argument gives.
func (a Argument) attributes(name string) []string {
	switch {
	case a.Option || a.Content:
		return nil
	case len(a.Attributes) > 0:
		return a.Attributes
	}
	return []string{name}
}

// AttributesOf returns the names of the attributes that an argument of a type gives.
func AttributesOf(kind Type, name string) []string { return kind.Arguments()[name].attributes(name) }

// Identifies tells whether an argument chooses which object of a type is
// managed: with another value, it is another object.
func Identifies(kind Type, name string) bool {
	return slices.Contains(kind.Arguments()[name].attributes(name), kind.Key())
}

// Keep returns what the arguments of a type with these names give. None of them
// identifies the object.
func Keep(kind Type, names []string) *Kept {
	if len(names) == 0 {
		return nil
	}
	k := &Kept{kind: kind, arguments: kind.Arguments(), names: slices.Sorted(slices.Values(names)), attributes: map[string]bool{}}
	for _, name := range k.names {
		k.content = k.content || k.arguments[name].Content
		for _, attribute := range k.arguments[name].attributes(name) {
			k.attributes[attribute] = true
		}
	}
	return k
}

// Names returns the names of the arguments, sorted.
func (k *Kept) Names() []string {
	if k == nil {
		return nil
	}
	return k.names
}

// Attribute tells whether an attribute of the object is kept.
func (k *Kept) Attribute(name string) bool { return k != nil && k.attributes[name] }

// Content tells whether the content of the object is kept.
func (k *Kept) Content() bool { return k != nil && k.content }

// Versions tells whether the version of a package is kept. The versions of what
// came with it, and their files, then change with it.
func (k *Kept) Versions() bool {
	if k == nil {
		return false
	}
	_, brings := k.kind.(Bringer)
	return brings && k.attributes["version"]
}

// Needs tells whether an argument with this name must have a value to describe an
// object that exists; last are the options that the object had, nil when there
// are none to keep.
func (k *Kept) Needs(name string, last map[string]string) bool {
	if k == nil || !slices.Contains(k.names, name) {
		return true
	}
	return k.arguments[name].Option && last == nil
}

// Object returns the object that valid arguments describe when it exists: what
// is kept has the value that was found. The options, which cannot be read, are the
// last ones, or those of the arguments when last is nil.
func (k *Kept) Object(arguments map[string]string, found *Object, last map[string]string) *Object {
	rest := maps.Clone(arguments)
	for _, name := range k.names {
		if !k.arguments[name].Option || last != nil {
			delete(rest, name)
		}
	}
	object := k.kind.Object(rest)
	for _, name := range k.names {
		argument := k.arguments[name]
		if argument.Option {
			value, ok := last[name]
			if !ok && argument.Required {
				// The state may come from a version that did not have it.
				value, ok = arguments[name]
			}
			if ok {
				if object.Options == nil {
					object.Options = map[string]string{}
				}
				object.Options[name] = value
			}
			continue
		}
		if argument.Content {
			object.Content = found.Content
		}
		for _, attribute := range argument.attributes(name) {
			// The write leaves alone what can be left out, without a value.
			if _, always := object.Attributes[attribute]; !always && !argument.Required {
				continue
			}
			delete(object.Attributes, attribute)
			if value, ok := found.Attributes[attribute]; ok {
				object.Attributes[attribute] = value
			}
		}
	}
	return object
}

// Without returns an object without what is kept, to compare the rest. It is nil
// for an absent object.
func (k *Kept) Without(object *Object) *Object {
	if k == nil || object == nil {
		return object
	}
	rest := *object
	rest.Attributes = maps.Clone(object.Attributes)
	maps.DeleteFunc(rest.Attributes, func(name, _ string) bool { return k.attributes[name] })
	if k.content || k.Versions() {
		rest.Content = nil
	}
	if k.Versions() {
		rest.Brought = maps.Clone(object.Brought)
		for name := range rest.Brought {
			rest.Brought[name] = ""
		}
	}
	return &rest
}
