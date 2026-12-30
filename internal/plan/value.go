// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// ShowValue writes a value as in HCL. What is sensitive, or not known yet, is told
// instead of shown.
func ShowValue(value cty.Value) string { return format(partsOf(value)) }

// ShowWhole is ShowValue with what is sensitive too.
func ShowWhole(value cty.Value) string {
	value, _ = value.UnmarkDeep()
	return ShowValue(value)
}

func partsOf(value cty.Value) string {
	switch {
	case value.IsMarked():
		return hiddenOutput
	case !value.IsKnown():
		return laterValue
	case value.IsNull() || !value.CanIterateElements():
		return inHCL(value)
	}
	if ty := value.Type(); !ty.IsObjectType() && !ty.IsMapType() {
		var parts []string
		for _, one := range value.AsValueSlice() {
			parts = append(parts, partsOf(one))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	all := value.AsValueMap()
	if len(all) == 0 {
		return "{}"
	}
	text := "{\n"
	for _, name := range slices.Sorted(maps.Keys(all)) {
		key := name
		if !hclsyntax.ValidIdentifier(name) {
			key = inHCL(cty.StringVal(name))
		}
		text += key + " = " + partsOf(all[name]) + "\n"
	}
	return text + "}"
}
