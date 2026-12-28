// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package resource holds the types of resources and what they do on the
// machine they run on.
package resource

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/opentofa/opentofa/internal/config"
)

// Object is the state of a resource, desired or found on a machine.
type Object struct {
	Attributes map[string]string
	Content    []byte
}

// Digest is the SHA-256 sum of the content.
func (o *Object) Digest() string {
	sum := sha256.Sum256(o.Content)
	return hex.EncodeToString(sum[:])
}

// Equal tells whether two objects are the same; nil is an absent object.
func (o *Object) Equal(other *Object) bool {
	if o == nil || other == nil {
		return o == other
	}
	return maps.Equal(o.Attributes, other.Attributes) && bytes.Equal(o.Content, other.Content)
}

// Argument is an argument of a type of resource. All are strings.
type Argument struct {
	Required bool
	// Check returns what is wrong with a value, or an empty string.
	Check func(value string) string
}

// Type is a type of resource.
type Type interface {
	// Key is the attribute that identifies an object on a machine.
	Key() string
	Arguments() map[string]Argument
	// Object returns the object that valid arguments describe.
	Object(arguments map[string]string) *Object
	// Read returns the object found on the machine, nil when it is absent.
	Read(key string) (*Object, error)
	// Write creates or updates the object.
	Write(object *Object) error
	// Delete removes the object, which may be absent.
	Delete(key string) error
}

var types = map[string]Type{"file": File{}}

// Lookup returns a type of resource by name.
func Lookup(name string) (Type, bool) {
	t, ok := types[name]
	return t, ok
}

// Decode checks the arguments of a resource and returns the object they
// describe. The object is nil when a value is wrong or not known yet: the
// second result tells whether every value is known.
func Decode(declared *config.Resource) (*Object, bool, hcl.Diagnostics) {
	t, ok := Lookup(declared.Type)
	if !ok {
		return nil, true, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Unknown resource type",
			Detail:   fmt.Sprintf("There is no resource type %q. The types are: %s.", declared.Type, names(types)),
			Subject:  declared.Range.Ptr(),
		}}
	}

	var diags hcl.Diagnostics
	arguments := t.Arguments()
	for _, name := range slices.Sorted(maps.Keys(declared.Attributes)) {
		if _, ok := arguments[name]; !ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unsupported argument",
				Detail:   fmt.Sprintf("A resource %q has no argument %q. The arguments are: %s.", declared.Type, name, names(arguments)),
				Subject:  declared.Attributes[name].NameRange.Ptr(),
			})
		}
	}

	known := true
	values := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(arguments)) {
		attribute, ok := declared.Attributes[name]
		if !ok {
			if arguments[name].Required {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Missing argument",
					Detail:   fmt.Sprintf("The argument %q is required.", name),
					Subject:  declared.Range.Ptr(),
				})
			}
			continue
		}
		value, err := convert.Convert(declared.Value.GetAttr(name), cty.String)
		problem := ""
		switch {
		case err != nil:
			problem = "The value does not have the expected type: " + err.Error() + "."
		case !value.IsKnown():
			known = false
		case value.IsNull():
			if arguments[name].Required {
				problem = fmt.Sprintf("The argument %q cannot be null.", name)
			}
		default:
			values[name] = value.AsString()
			if check := arguments[name].Check; check != nil {
				problem = check(values[name])
			}
		}
		if problem != "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid value",
				Detail:   problem,
				Subject:  attribute.Expr.Range().Ptr(),
			})
		}
	}
	if diags.HasErrors() || !known {
		return nil, known, diags
	}
	return t.Object(values), true, diags
}

func names[V any](m map[string]V) string {
	return strings.Join(slices.Sorted(maps.Keys(m)), ", ")
}
