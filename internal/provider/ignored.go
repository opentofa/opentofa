// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

// Ignored tells which parts of an object keep their value once it exists.
type Ignored struct {
	// All tells that the whole object does.
	All   bool
	Paths []cty.Path
	// Erase holds, by name of an attribute that is a string, what removes from its
	// value the parts that make no difference. A value keeps the former one when
	// nothing else differs.
	Erase map[string]func(string) string
}

// None tells that nothing is ignored.
func (i Ignored) None() bool { return !i.All && len(i.Paths)+len(i.Erase) == 0 }

// Names returns the names of the attributes and of the blocks of an object that
// have an ignored part.
func (i Ignored) Names(b *Block) []string {
	var names []string
	for name := range b.Type().AttributeTypes() {
		if i.All || i.Erase[name] != nil || slices.ContainsFunc(i.Paths, func(path cty.Path) bool { return path[0].(cty.GetAttrStep).Name == name }) {
			names = append(names, name)
		}
	}
	return names
}

// Path returns the path that a reference, such as tags["Name"] or list[0], names
// in a block. The second result tells that only the provider gives its value.
func (b *Block) Path(reference hcl.Traversal) (cty.Path, bool, error) {
	return b.path(cty.Path{}, reference)
}

func (b *Block) path(from cty.Path, reference hcl.Traversal) (cty.Path, bool, error) {
	name, ok := nameOf(reference[0])
	if !ok {
		return nil, false, fmt.Errorf("%s has no element: a name comes after it", orObject(from))
	}
	here, rest := from.GetAttr(name), reference[1:]
	if attribute, ok := b.Attributes[name]; ok {
		if attribute.Computed && !attribute.Optional {
			return here, true, nil
		}
		if attribute.Nested != nil {
			return attribute.Nested.path(here, rest)
		}
		path, err := pathInside(attribute.Type, here, rest)
		return path, false, err
	}
	if nested, ok := b.Blocks[name]; ok {
		return nested.path(here, rest)
	}
	return nil, false, fmt.Errorf("%s has no argument %q", orObject(from), name)
}

func (n *NestedBlock) path(from cty.Path, reference hcl.Traversal) (cty.Path, bool, error) {
	if len(reference) == 0 {
		return from, false, nil
	}
	if n.Nesting != Single && n.Nesting != Group {
		key := cty.String
		switch n.Nesting {
		case Set:
			return nil, false, inSet(from)
		case List:
			key = cty.Number
		}
		step, err := indexOf(from, reference[0], key)
		if err != nil {
			return nil, false, err
		}
		if from, reference = append(slices.Clip(from), step), reference[1:]; len(reference) == 0 {
			return from, false, nil
		}
	}
	return n.Block.path(from, reference)
}

// pathInside returns the path of a part of a value.
func pathInside(ty cty.Type, from cty.Path, reference hcl.Traversal) (cty.Path, error) {
	for _, step := range reference {
		name, named := nameOf(step)
		var next cty.PathStep
		var err error
		switch {
		case ty == cty.DynamicPseudoType:
			if index, ok := step.(hcl.TraverseIndex); ok && index.Key.Type() == cty.Number {
				next, err = indexOf(from, step, cty.Number)
			} else {
				next = cty.IndexStep{Key: cty.StringVal(name)}
			}
		case ty.IsObjectType():
			if !named || !ty.HasAttribute(name) {
				return nil, fmt.Errorf("%s has no such attribute", PathText(from))
			}
			next, ty = cty.GetAttrStep{Name: name}, ty.AttributeType(name)
		case ty.IsMapType():
			next, err = indexOf(from, step, cty.String)
			ty = ty.ElementType()
		case ty.IsListType():
			next, err = indexOf(from, step, cty.Number)
			ty = ty.ElementType()
		case ty.IsTupleType():
			next, err = indexOf(from, step, cty.Number)
			if err == nil {
				at, _ := next.(cty.IndexStep).Key.AsBigFloat().Int64()
				if at >= int64(ty.Length()) {
					return nil, fmt.Errorf("%s has fewer elements", PathText(from))
				}
				ty = ty.TupleElementType(int(at))
			}
		case ty.IsSetType():
			return nil, inSet(from)
		default:
			return nil, fmt.Errorf("%s has no parts", PathText(from))
		}
		if err != nil {
			return nil, err
		}
		from = append(slices.Clip(from), next)
	}
	return from, nil
}

func inSet(path cty.Path) error {
	return fmt.Errorf("%s is a set, whose elements have no name: it can only be ignored as a whole", PathText(path))
}

func orObject(path cty.Path) string {
	if len(path) == 0 {
		return "the resource"
	}
	return PathText(path)
}

func nameOf(step hcl.Traverser) (string, bool) {
	switch step := step.(type) {
	case hcl.TraverseRoot:
		return step.Name, true
	case hcl.TraverseAttr:
		return step.Name, true
	case hcl.TraverseIndex:
		if step.Key.Type() == cty.String {
			return step.Key.AsString(), true
		}
	}
	return "", false
}

func indexOf(from cty.Path, step hcl.Traverser, ty cty.Type) (cty.PathStep, error) {
	key := cty.NilVal
	if index, ok := step.(hcl.TraverseIndex); ok {
		key = index.Key
	} else if name, ok := nameOf(step); ok {
		key = cty.StringVal(name)
	}
	key, err := convert.Convert(key, ty)
	if err == nil && ty == cty.Number && (!key.AsBigFloat().IsInt() || key.LessThan(cty.Zero).True()) {
		err = errors.New("not a position")
	}
	if err != nil {
		return nil, fmt.Errorf("an element of %s is named by a %s", PathText(from), map[cty.Type]string{cty.String: `key, such as ["name"]`, cty.Number: "number from 0, such as [0]"}[ty])
	}
	return cty.IndexStep{Key: key}, nil
}

// declared returns what is declared of an object that exists: what is ignored has
// its former value, without what only the provider can give.
func (b *Block) declared(prior, declared cty.Value, ignored Ignored) cty.Value {
	if ignored.None() || prior.IsNull() {
		return declared
	}
	return ignored.Keep(b.written(prior), declared)
}

// Keep returns a value whose ignored parts are those of a former value.
func (i Ignored) Keep(former, value cty.Value) cty.Value {
	if former.IsNull() || value.IsNull() {
		return value
	}
	if i.All {
		return former
	}
	for _, path := range i.Paths {
		value = replacePart(value, former, path)
	}
	return i.eachText(value, func(name, text string) string {
		if old, ok := textOf(former, name); ok && i.Erase[name](old) == i.Erase[name](text) {
			return old
		}
		return text
	})
}

// Without returns a value without the parts of its strings that make no difference,
// to compare the rest.
func (i Ignored) Without(value cty.Value) cty.Value {
	return i.eachText(value, func(name, text string) string { return i.Erase[name](text) })
}

// eachText changes the strings of a value that have ignored parts.
func (i Ignored) eachText(value cty.Value, change func(name, text string) string) cty.Value {
	if len(i.Erase) == 0 || value == cty.NilVal || value.IsNull() || !value.IsKnown() {
		return value
	}
	values := value.AsValueMap()
	for name := range i.Erase {
		if text, ok := textOf(value, name); ok {
			values[name] = cty.StringVal(change(name, text))
		}
	}
	return cty.ObjectVal(values)
}

// textOf returns the string that an attribute of an object has, false without any.
func textOf(object cty.Value, name string) (string, bool) {
	if object.IsNull() || !object.IsKnown() {
		return "", false
	}
	value := object.GetAttr(name)
	if value.IsNull() || !value.IsKnown() || value.Type() != cty.String {
		return "", false
	}
	return value.AsString(), true
}

// replacePart gives to a part of a value the one that it has in a former value. A
// key of a map comes back when it is missing, and goes when it is new. A part that
// is not in both values stays as it is.
func replacePart(value, former cty.Value, path cty.Path) cty.Value {
	if len(path) == 0 {
		return former
	}
	if !value.IsKnown() || !former.IsKnown() {
		return value
	}
	index, isIndex := path[0].(cty.IndexStep)
	if isIndex && index.Key.Type() == cty.Number {
		if value.IsNull() || former.IsNull() || !isSequence(value.Type()) || !isSequence(former.Type()) {
			return value
		}
		at, _ := index.Key.AsBigFloat().Int64()
		if at >= int64(value.LengthInt()) || at >= int64(former.LengthInt()) {
			return value
		}
		elements := value.AsValueSlice()
		elements[at] = replacePart(elements[at], former.AsValueSlice()[at], path[1:])
		return collection(value, elements)
	}
	name := ""
	if isIndex {
		name = index.Key.AsString()
	} else {
		name = path[0].(cty.GetAttrStep).Name
	}
	isMap := value.Type().IsMapType()
	if !isMap && (value.IsNull() || former.IsNull() || !value.Type().IsObjectType()) || !former.Type().IsMapType() && !former.Type().IsObjectType() {
		return value
	}
	elements, before := map[string]cty.Value{}, map[string]cty.Value{}
	if !value.IsNull() {
		elements = nonNil(value.AsValueMap())
	}
	if !former.IsNull() {
		before = former.AsValueMap()
	}
	old, had := before[name]
	current, has := elements[name]
	switch {
	case !had && !has:
		return value
	case len(path) > 1 && (!had || !has):
		return value
	case len(path) > 1:
		elements[name] = replacePart(current, old, path[1:])
	case had:
		elements[name] = old
	default:
		delete(elements, name)
	}
	switch {
	case !isMap:
		return cty.ObjectVal(elements)
	case len(elements) == 0:
		return cty.MapValEmpty(value.Type().ElementType())
	case !cty.CanMapVal(elements):
		return value
	}
	return cty.MapVal(elements)
}

func nonNil(elements map[string]cty.Value) map[string]cty.Value {
	if elements == nil {
		return map[string]cty.Value{}
	}
	return elements
}

func isSequence(ty cty.Type) bool { return ty.IsListType() || ty.IsTupleType() }

// collection returns a list, a set or a tuple like another one, with other
// elements.
func collection(like cty.Value, elements []cty.Value) cty.Value {
	switch {
	case like.Type().IsTupleType():
		return cty.TupleVal(elements)
	case !cty.CanListVal(elements) || len(elements) == 0:
		return like
	case like.Type().IsSetType():
		return cty.SetVal(elements)
	}
	return cty.ListVal(elements)
}

// written returns a value as it can be declared: what only the provider gives is
// null.
func (b *Block) written(value cty.Value) cty.Value {
	if value.IsNull() || !value.IsKnown() {
		return value
	}
	values := value.AsValueMap()
	for name, attribute := range b.Attributes {
		switch {
		case attribute.Computed && !attribute.Optional:
			values[name] = cty.NullVal(attribute.Type)
		case attribute.Nested != nil:
			values[name] = attribute.Nested.writtenAll(values[name])
		}
	}
	for name, nested := range b.Blocks {
		values[name] = nested.writtenAll(values[name])
	}
	return cty.ObjectVal(values)
}

// writtenAll does the same for the value of all the blocks with a name.
func (n *NestedBlock) writtenAll(value cty.Value) cty.Value {
	switch {
	case n.Nesting == Single || n.Nesting == Group:
		return n.written(value)
	case value.IsNull() || !value.IsKnown() || value.LengthInt() == 0:
		return value
	case n.Nesting == Map:
		values := value.AsValueMap()
		for key, one := range values {
			values[key] = n.written(one)
		}
		if value.Type().IsObjectType() {
			return cty.ObjectVal(values)
		}
		return cty.MapVal(values)
	}
	values := value.AsValueSlice()
	for i, one := range values {
		values[i] = n.written(one)
	}
	return collection(value, values)
}
