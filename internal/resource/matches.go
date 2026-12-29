// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"errors"
	"maps"
	"regexp"
	"slices"
)

// Eraser removes from a text what some regular expressions match. The nil value
// removes nothing.
type Eraser []*regexp.Regexp

// NewEraser returns what removes the matches of expressions, one after the other.
func NewEraser(expressions []string) (Eraser, error) {
	var eraser Eraser
	for _, text := range expressions {
		expression, err := regexp.Compile(text)
		if err != nil {
			return nil, err
		}
		if expression.MatchString("") {
			return nil, errors.New("it matches the empty text")
		}
		eraser = append(eraser, expression)
	}
	return eraser, nil
}

// Erase returns a text without the matches.
func (e Eraser) Erase(text string) string {
	for _, expression := range e {
		text = expression.ReplaceAllLiteralString(text, "")
	}
	return text
}

// Same tells whether two texts are equal once the matches are erased.
func (e Eraser) Same(a, b string) bool { return a == b || e.Erase(a) == e.Erase(b) }

// Matches is what is ignored in the texts that some arguments give to an object.
// The nil value ignores nothing.
type Matches struct {
	expressions map[string][]string
	// attributes holds what is erased from each attribute, and arguments the
	// attributes of each argument.
	attributes map[string]Eraser
	arguments  map[string][]string
	// content is what is erased from the content that contentOf gives.
	content   Eraser
	contentOf string
}

// Match returns what expressions, by argument of a type, ignore in its objects.
func Match(kind Type, expressions map[string][]string) (*Matches, error) {
	if len(expressions) == 0 {
		return nil, nil
	}
	m := &Matches{expressions: expressions, attributes: map[string]Eraser{}, arguments: map[string][]string{}}
	for name, list := range expressions {
		eraser, err := NewEraser(list)
		if err != nil {
			return nil, err
		}
		argument := kind.Arguments()[name]
		if argument.Content {
			m.content, m.contentOf = eraser, name
		}
		m.arguments[name] = argument.attributes(name)
		for _, attribute := range m.arguments[name] {
			m.attributes[attribute] = eraser
		}
	}
	return m, nil
}

// Expressions returns the expressions, by argument.
func (m *Matches) Expressions() map[string][]string {
	if m == nil {
		return nil
	}
	return m.expressions
}

// OfContent returns the expressions of the argument that gives the content.
func (m *Matches) OfContent() []string {
	if m == nil {
		return nil
	}
	return m.expressions[m.contentOf]
}

// SameContent tells whether two contents only differ in what is ignored.
func (m *Matches) SameContent(a, b []byte) bool {
	return bytes.Equal(a, b) || m != nil && m.content.Same(string(a), string(b))
}

// SameAttribute tells whether two values of an attribute only differ in what is
// ignored.
func (m *Matches) SameAttribute(name, a, b string) bool {
	return a == b || m != nil && m.attributes[name].Same(a, b)
}

// Erase returns an object without what is ignored, to compare the rest. It is nil
// for an absent object.
func (m *Matches) Erase(object *Object) *Object {
	if m == nil || object == nil {
		return object
	}
	rest := *object
	rest.Attributes = maps.Clone(object.Attributes)
	for name, eraser := range m.attributes {
		if value, ok := rest.Attributes[name]; ok {
			rest.Attributes[name] = eraser.Erase(value)
		}
	}
	if m.content != nil && object.Content != nil {
		rest.Content = []byte(m.content.Erase(string(object.Content)))
	}
	return &rest
}

// Keep returns a desired object with the texts that were found, for those that only
// differ in what is ignored: they are not a change. It also returns the names of
// their arguments, sorted.
func (m *Matches) Keep(desired, found *Object) (*Object, []string) {
	if m == nil || desired == nil || found == nil {
		return desired, nil
	}
	kept := *desired
	kept.Attributes = maps.Clone(desired.Attributes)
	var names []string
	for _, name := range slices.Sorted(maps.Keys(m.arguments)) {
		same, different := true, false
		for _, attribute := range m.arguments[name] {
			want, declared := desired.Attributes[attribute]
			got, there := found.Attributes[attribute]
			same = same && declared == there && m.SameAttribute(attribute, want, got)
			different = different || want != got
		}
		if name == m.contentOf {
			same = desired.Content != nil && found.Content != nil && m.SameContent(desired.Content, found.Content)
			different = !bytes.Equal(desired.Content, found.Content)
		}
		if !same || !different {
			continue
		}
		names = append(names, name)
		if name == m.contentOf {
			kept.Content = found.Content
		}
		for _, attribute := range m.arguments[name] {
			kept.Attributes[attribute] = found.Attributes[attribute]
		}
	}
	return &kept, names
}
