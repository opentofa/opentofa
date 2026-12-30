// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"
)

// Spec tells how to read a block written in HCL. Its result has the type of the
// block.
func (b *Block) Spec() hcldec.Spec {
	spec := hcldec.ObjectSpec{}
	for name, attribute := range b.Attributes {
		spec[name] = &hcldec.AttrSpec{Name: name, Type: attribute.writtenType(), Required: attribute.Required}
	}
	for name, nested := range b.Blocks {
		inside := nested.Spec()
		dynamic := nested.Type().HasDynamicTypes()
		least, most := int(nested.Min), int(nested.Max)
		switch nested.Nesting {
		case Single:
			spec[name] = &hcldec.BlockSpec{TypeName: name, Nested: inside, Required: least > 0}
		case Group:
			spec[name] = &hcldec.DefaultSpec{
				Primary: &hcldec.BlockSpec{TypeName: name, Nested: inside},
				Default: &hcldec.LiteralSpec{Value: nested.empty()},
			}
		case List:
			if dynamic {
				spec[name] = &hcldec.BlockTupleSpec{TypeName: name, Nested: inside, MinItems: least, MaxItems: most}
			} else {
				spec[name] = &hcldec.BlockListSpec{TypeName: name, Nested: inside, MinItems: least, MaxItems: most}
			}
		case Set:
			spec[name] = &hcldec.BlockSetSpec{TypeName: name, Nested: inside, MinItems: least, MaxItems: most}
		case Map:
			if dynamic {
				spec[name] = &hcldec.BlockObjectSpec{TypeName: name, Nested: inside, LabelNames: []string{"key"}}
			} else {
				spec[name] = &hcldec.BlockMapSpec{TypeName: name, Nested: inside, LabelNames: []string{"key"}}
			}
		}
	}
	return spec
}

// writtenType is the type of an attribute as it is declared: what is not required
// inside it can be left out.
func (a *Attribute) writtenType() cty.Type {
	if a.Nested == nil {
		return a.Type
	}
	types := map[string]cty.Type{}
	var optional []string
	for name, inside := range a.Nested.Attributes {
		types[name] = inside.writtenType()
		if !inside.Required {
			optional = append(optional, name)
		}
	}
	object := cty.ObjectWithOptionalAttrs(types, optional)
	switch a.Nested.Nesting {
	case List:
		return cty.List(object)
	case Set:
		return cty.Set(object)
	case Map:
		return cty.Map(object)
	}
	return object
}

// empty returns the value of a block that declares nothing.
func (b *Block) empty() cty.Value {
	values := map[string]cty.Value{}
	for name, ty := range b.Type().AttributeTypes() {
		nested, ok := b.Blocks[name]
		switch {
		case !ok || nested.Nesting == Single:
			values[name] = cty.NullVal(ty)
		case nested.Nesting == Group:
			values[name] = nested.empty()
		case ty == cty.DynamicPseudoType && nested.Nesting == List:
			values[name] = cty.EmptyTupleVal
		case ty == cty.DynamicPseudoType:
			values[name] = cty.EmptyObjectVal
		case nested.Nesting == List:
			values[name] = cty.ListValEmpty(ty.ElementType())
		case nested.Nesting == Set:
			values[name] = cty.SetValEmpty(ty.ElementType())
		default:
			values[name] = cty.MapValEmpty(ty.ElementType())
		}
	}
	return cty.ObjectVal(values)
}

// Unknown returns a declared value whose computed parts are unknown: what is
// known of an object before the provider plans it.
func (b *Block) Unknown(declared cty.Value) cty.Value {
	if declared.IsNull() || !declared.IsKnown() {
		return declared
	}
	values := declared.AsValueMap()
	for name, attribute := range b.Attributes {
		if attribute.Computed && values[name].IsNull() {
			values[name] = cty.UnknownVal(attribute.Type)
		} else if attribute.Nested != nil && attribute.Nested.computes() && !values[name].IsNull() {
			values[name] = cty.UnknownVal(attribute.Type)
		}
	}
	for name, nested := range b.Blocks {
		if nested.computes() {
			value, _ := values[name].Unmark()
			if !value.IsNull() && (!value.IsKnown() || !value.CanIterateElements() || value.LengthInt() > 0) {
				values[name] = cty.UnknownVal(b.Type().AttributeType(name))
			}
		}
	}
	return cty.ObjectVal(values)
}

// computes tells whether a part of the block is computed.
func (b *Block) computes() bool {
	for _, attribute := range b.Attributes {
		if attribute.Computed || attribute.Nested != nil && attribute.Nested.computes() {
			return true
		}
	}
	for _, nested := range b.Blocks {
		if nested.computes() {
			return true
		}
	}
	return false
}

// Mark puts a mark on the sensitive attributes of the value of a block.
func (b *Block) Mark(value cty.Value, mark any) cty.Value {
	inside, marks := value.Unmark()
	if inside.IsNull() || !inside.IsKnown() {
		return value
	}
	values := inside.AsValueMap()
	for name, attribute := range b.Attributes {
		if attribute.Sensitive || attribute.Nested != nil && attribute.Nested.sensitive() {
			values[name] = values[name].Mark(mark)
		}
	}
	for name, nested := range b.Blocks {
		if !nested.sensitive() {
			continue
		}
		if nested.Nesting == Single || nested.Nesting == Group {
			values[name] = nested.Mark(values[name], mark)
		} else {
			// One mark for all of them: an element of a set has no mark of its own.
			values[name] = values[name].Mark(mark)
		}
	}
	return cty.ObjectVal(values).WithMarks(marks)
}

// sensitive tells whether a part of the block is sensitive.
func (b *Block) sensitive() bool {
	for _, attribute := range b.Attributes {
		if attribute.Sensitive || attribute.Nested != nil && attribute.Nested.sensitive() {
			return true
		}
	}
	for _, nested := range b.Blocks {
		if nested.sensitive() {
			return true
		}
	}
	return false
}
