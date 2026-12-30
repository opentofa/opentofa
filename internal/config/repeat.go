// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

// repetition tells how many times a block is declared: once, count times or
// once for each element of for_each.
type repetition struct {
	count, forEach hcl.Expression
}

var repetitionSchema = []hcl.AttributeSchema{{Name: "count"}, {Name: "for_each"}}

func decodeRepetition(content *hcl.BodyContent) (repetition, hcl.Diagnostics) {
	var r repetition
	if attribute, ok := content.Attributes["count"]; ok {
		r.count = attribute.Expr
	}
	if attribute, ok := content.Attributes["for_each"]; ok {
		r.forEach = attribute.Expr
		if r.count != nil {
			return r, hcl.Diagnostics{{
				Severity: hcl.DiagError,
				Summary:  "Two repetitions",
				Detail:   "A block has count or for_each, not both.",
				Subject:  attribute.NameRange.Ptr(),
			}}
		}
	}
	return r, nil
}

func (r repetition) expressions() []hcl.Expression {
	var list []hcl.Expression
	for _, expr := range []hcl.Expression{r.count, r.forEach} {
		if expr != nil {
			list = append(list, expr)
		}
	}
	return list
}

// provides tells whether a name, each or count, has a meaning in the block.
func (r repetition) provides(name string) bool {
	return name == "each" && r.forEach != nil || name == "count" && r.count != nil
}

// instance is one of the declarations a block makes.
type instance struct {
	// suffix comes after the name of the block in the address: ["key"], [0] or
	// nothing.
	suffix string
	key    string
	// variables are each or count.
	variables map[string]cty.Value
}

// name tells in the errors of an instance which one has them: the others may have none.
func (i instance) name(diags hcl.Diagnostics) {
	if i.suffix == "" || i.suffix == unknownSuffix {
		return
	}
	for _, diagnostic := range diags {
		if diagnostic.Severity == hcl.DiagError {
			diagnostic.Detail = strings.TrimSpace(diagnostic.Detail + " This is about the instance " + i.suffix + " of the block.")
		}
	}
}

// unknownSuffix is the one of the only instance of a block whose repetition is
// not known yet.
const unknownSuffix = "[?]"

func suffixOf(key cty.Value) string {
	if key.Type() == cty.Number {
		return "[" + key.AsBigFloat().Text('f', -1) + "]"
	}
	return "[" + strconv.Quote(key.AsString()) + "]"
}

func eachInstance(suffix string, key, value cty.Value) instance {
	return instance{suffix: suffix, variables: map[string]cty.Value{"each": cty.ObjectVal(map[string]cty.Value{"key": key, "value": value})}}
}

func countInstance(suffix string, index cty.Value) instance {
	return instance{suffix: suffix, variables: map[string]cty.Value{"count": cty.ObjectVal(map[string]cty.Value{"index": index})}}
}

// instances returns the instances of a block.
func (r repetition) instances(known scope) ([]instance, hcl.Diagnostics) {
	switch {
	case r.count != nil:
		return r.counted(known)
	case r.forEach != nil:
		return r.forEachElement(known)
	}
	return []instance{{}}, nil
}

func (r repetition) counted(known scope) ([]instance, hcl.Diagnostics) {
	unknown := []instance{countInstance(unknownSuffix, cty.UnknownVal(cty.Number))}
	value, diags := known.of(r.count)
	if !diags.HasErrors() {
		value, diags = convertTo(value, cty.Number, r.count)
	}
	if !diags.HasErrors() {
		value, diags = shown(value, r.count)
	}
	if diags.HasErrors() {
		return nil, diags
	}
	if !value.IsKnown() {
		return unknown, nil
	}
	count := int64(-1)
	if !value.IsNull() && value.AsBigFloat().IsInt() {
		count, _ = value.AsBigFloat().Int64()
	}
	if count < 0 {
		return nil, invalid(r.count, "count is a whole number, 0 or more.")
	}
	var list []instance
	for i := range count {
		index := cty.NumberIntVal(i)
		list = append(list, countInstance(suffixOf(index), index))
	}
	return list, nil
}

func (r repetition) forEachElement(known scope) ([]instance, hcl.Diagnostics) {
	value, diags := known.of(r.forEach)
	if !diags.HasErrors() {
		// The values may be sensitive, but not the keys: they are in the
		// addresses.
		if value.IsMarked() {
			value, diags = shown(value, r.forEach)
		}
	}
	if diags.HasErrors() {
		return nil, diags
	}
	ty := value.Type()
	if !value.IsKnown() {
		if ty != cty.DynamicPseudoType && !ty.IsMapType() && !ty.IsObjectType() && !ty.IsSetType() {
			return nil, invalid(r.forEach, wrongForEach)
		}
		return []instance{eachInstance(unknownSuffix, cty.UnknownVal(cty.String), cty.DynamicVal)}, nil
	}
	if value.IsNull() || !ty.IsMapType() && !ty.IsObjectType() && !ty.IsSetType() {
		return nil, invalid(r.forEach, wrongForEach)
	}
	var list []instance
	for elements := value.ElementIterator(); elements.Next(); {
		key, element := elements.Element()
		if ty.IsSetType() {
			if key.Type() != cty.String {
				return nil, invalid(r.forEach, wrongForEach)
			}
			if !key.IsKnown() {
				return []instance{eachInstance(unknownSuffix, cty.UnknownVal(cty.String), cty.DynamicVal)}, nil
			}
			if key.IsNull() {
				return nil, invalid(r.forEach, "A key of for_each cannot be null.")
			}
			element = key
		}
		one := eachInstance(suffixOf(key), key, element)
		one.key = key.AsString()
		list = append(list, one)
	}
	return list, nil
}

const wrongForEach = "for_each is a map, an object or a set of strings. toset turns a list of strings into a set."

// value groups the values of the instances, as a reference to the block sees
// them.
func (r repetition) value(instances []instance, values []cty.Value) cty.Value {
	switch {
	case len(instances) == 1 && instances[0].suffix == unknownSuffix:
		return cty.DynamicVal
	case r.count != nil:
		return cty.TupleVal(values)
	case r.forEach != nil:
		byKey := map[string]cty.Value{}
		for i, one := range instances {
			byKey[one.key] = values[i]
		}
		return cty.ObjectVal(byKey)
	}
	return values[0]
}

// suffix returns the suffix of the instance that a key names.
func (r repetition) suffix(key cty.Value, expr hcl.Expression) (string, hcl.Diagnostics) {
	ty := cty.String
	if r.count != nil {
		ty = cty.Number
	}
	key, diags := shown(key, expr)
	if diags.HasErrors() {
		return "", diags
	}
	key, err := convert.Convert(key, ty)
	if err != nil || key.IsNull() {
		return "", invalid(expr, fmt.Sprintf("This block is declared several times: its key is a %s.", ty.FriendlyName()))
	}
	if !key.IsKnown() {
		return unknownSuffix, nil
	}
	return suffixOf(key), nil
}

func invalid(expr hcl.Expression, detail string) hcl.Diagnostics {
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid value", Detail: detail, Subject: expr.Range().Ptr()}}
}
