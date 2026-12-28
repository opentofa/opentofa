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
// describe. The object is nil when a value is wrong or not known yet: the
// second result tells whether every value is known.
func decode(declared *config.Resource) (*resource.Object, bool, hcl.Diagnostics) {
	t, ok := resource.Lookup(declared.Type)
	if !ok {
		return nil, true, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Unknown resource type",
			Detail:   fmt.Sprintf("There is no resource type %q. The types are: %s.", declared.Type, strings.Join(resource.Types(), ", ")),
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
		marked := declared.Value.GetAttr(name)
		value, _ := marked.UnmarkDeep()
		value, err := convert.Convert(value, cty.String)
		problem := ""
		switch {
		case config.IsSensitive(marked) && !arguments[name].Secret:
			problem = "This argument is shown and saved with the resource: it cannot use a sensitive value."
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
