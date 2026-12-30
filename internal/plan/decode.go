// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
)

// decode checks the arguments of a resource and returns the object they
// describe, with its key. The object is nil when a value is wrong or not known
// yet; the key is empty when it is not known.
func decode(declared *config.Resource) (*resource.Object, string, hcl.Diagnostics) {
	t, diags := decodeTarget(declared)
	return t.object, t.key, diags
}

// decodeTarget checks the arguments of a resource and returns what they describe,
// without its host.
func decodeTarget(declared *config.Resource) (target, hcl.Diagnostics) {
	kind, ok := resource.Lookup(declared.Type)
	if !ok {
		return target{}, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Unknown resource type",
			Detail:   fmt.Sprintf("There is no resource type %q. The types are: %s.", declared.Type, strings.Join(resource.Types(), ", ")),
			Subject:  declared.Range.Ptr(),
		}}
	}

	values, unknown, diags := decodeArguments("A resource", declared, kind.Arguments())
	kept, keptDiags := keptBy(declared, kind)
	diags = append(diags, keptDiags...)
	matches, matchesDiags := matchedBy(declared, kind)
	if diags = append(diags, matchesDiags...); diags.HasErrors() {
		return target{}, diags
	}
	t := target{declared: declared, kind: kind, values: values, unknown: unknown, kept: kept, matches: matches}
	if len(unknown) > 0 {
		// Most of the keys are an argument.
		t.key = values[kind.Key()]
		return t, diags
	}
	t.object = kind.Object(values)
	t.key = t.object.Attributes[kind.Key()]
	return t, diags
}

// decodeArguments checks the arguments of a resource or of an action, and
// returns those that are set. The second result holds the names of those whose
// value is not known.
func decodeArguments(what string, declared *config.Resource, arguments map[string]resource.Argument) (map[string]string, []string, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(declared.Attributes)) {
		if _, ok := arguments[name]; !ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unsupported argument",
				Detail:   fmt.Sprintf("%s %q has no argument %q. The arguments are: %s.", what, declared.Type, name, names(arguments)),
				Subject:  declared.Attributes[name].NameRange.Ptr(),
			})
		}
	}

	var notKnown []string
	secret := false
	values := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(arguments)) {
		attribute, ok := declared.Attributes[name]
		if other := arguments[name].OneOf; other > name {
			if _, both := declared.Attributes[other]; both == ok {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "One argument of two",
					Detail:   fmt.Sprintf("Either %q or %q is set, not both.", name, other),
					Subject:  declared.Range.Ptr(),
				})
			}
		}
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
		marked := declared.Value.GetAttr(name)
		secret = secret || config.IsSensitive(marked)
		value, _ := marked.UnmarkDeep()
		value, err := convertArgument(value, arguments[name])
		problem := ""
		switch {
		case config.IsSensitive(marked) && !arguments[name].Secret:
			problem = "This argument is shown and saved with the resource: it cannot use a sensitive value."
		case err != nil:
			problem = "The value does not have the expected type: " + err.Error() + "."
		case !value.IsWhollyKnown():
			notKnown = append(notKnown, name)
		case value.IsNull():
			if arguments[name].Required {
				problem = fmt.Sprintf("The argument %q cannot be null.", name)
			}
		default:
			if arguments[name].List {
				values[name], problem = joinList(value)
				if problem != "" {
					break
				}
			} else {
				values[name] = value.AsString()
			}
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
	for name, argument := range arguments {
		if _, set := values[name]; secret && !set && argument.WithSecret != "" && !unknown(declared, name) {
			values[name] = argument.WithSecret
		}
	}
	return values, notKnown, diags
}

// unknown tells whether an argument is set to a value that is not known yet.
func unknown(declared *config.Resource, name string) bool {
	_, set := declared.Attributes[name]
	return set && !declared.Value.GetAttr(name).IsWhollyKnown()
}

func convertArgument(value cty.Value, argument resource.Argument) (cty.Value, error) {
	if argument.List {
		return convert.Convert(value, cty.Set(cty.String))
	}
	return convert.Convert(value, cty.String)
}

// joinList returns the elements of a set of strings, sorted and separated by
// commas, or what is wrong with one.
func joinList(value cty.Value) (text, problem string) {
	var list []string
	for _, element := range value.AsValueSlice() {
		if element.IsNull() || element.AsString() == "" || strings.Contains(element.AsString(), ",") {
			return "", "An element of the list is null, empty or has a comma."
		}
		list = append(list, element.AsString())
	}
	slices.Sort(list)
	return strings.Join(list, ","), ""
}

func names[V any](m map[string]V) string {
	return strings.Join(slices.Sorted(maps.Keys(m)), ", ")
}
