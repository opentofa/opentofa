// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import "github.com/zclconf/go-cty/cty"

// proposed returns what an object becomes with a new configuration: what is
// declared, and the former values of what is computed. The provider then tells
// which of these change.
func proposed(block *Block, prior, declared cty.Value) cty.Value {
	if declared.IsNull() || !declared.IsKnown() {
		return declared
	}
	before := func(name string, ty cty.Type) cty.Value {
		if prior.IsNull() || !prior.IsKnown() {
			return cty.NullVal(ty)
		}
		return prior.GetAttr(name)
	}
	values := map[string]cty.Value{}
	for name, attribute := range block.Attributes {
		values[name] = declared.GetAttr(name)
		if attribute.Computed && values[name].IsNull() {
			values[name] = before(name, attribute.Type)
		} else if attribute.Nested != nil {
			values[name] = proposedNested(attribute.Nested, before(name, attribute.Type), values[name])
		}
	}
	for name, nested := range block.Blocks {
		value := declared.GetAttr(name)
		values[name] = proposedNested(nested, before(name, value.Type()), value)
	}
	return cty.ObjectVal(values)
}

func proposedNested(nested *NestedBlock, prior, declared cty.Value) cty.Value {
	if nested.Nesting == Single || nested.Nesting == Group {
		return proposed(&nested.Block, prior, declared)
	}
	if declared.IsNull() || !declared.IsKnown() || declared.LengthInt() == 0 {
		return declared
	}
	object := nested.Type()
	former := func(key cty.Value) cty.Value {
		if prior.IsNull() || !prior.IsKnown() {
			return cty.NullVal(object)
		}
		if prior.Type().IsObjectType() {
			if !prior.Type().HasAttribute(key.AsString()) {
				return cty.NullVal(object)
			}
			return prior.GetAttr(key.AsString())
		}
		if has := prior.HasIndex(key); !has.IsKnown() || has.False() {
			return cty.NullVal(object)
		}
		return prior.Index(key)
	}
	if nested.Nesting == Map {
		values := map[string]cty.Value{}
		for key, value := range declared.Elements() {
			values[key.AsString()] = proposed(&nested.Block, former(key), value)
		}
		if declared.Type().IsObjectType() {
			return cty.ObjectVal(values)
		}
		return cty.MapVal(values)
	}
	var values, left []cty.Value
	if nested.Nesting == Set && !prior.IsNull() && prior.IsKnown() {
		left = prior.AsValueSlice()
	}
	index := int64(0)
	for _, value := range declared.Elements() {
		before := cty.NullVal(object)
		if nested.Nesting == List {
			before = former(cty.NumberIntVal(index))
		}
		// An element of a set has no key: its former value is the one that the
		// declaration does not change.
		for i, candidate := range left {
			if proposed(&nested.Block, candidate, value).RawEquals(candidate) {
				before = candidate
				left = append(left[:i:i], left[i+1:]...)
				break
			}
		}
		values = append(values, proposed(&nested.Block, before, value))
		index++
	}
	switch {
	case nested.Nesting == Set:
		return cty.SetVal(values)
	case declared.Type().IsTupleType():
		return cty.TupleVal(values)
	}
	return cty.ListVal(values)
}
