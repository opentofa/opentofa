// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// maxRemovedName is the setting of the lifecycle of a host that tells how many of the hosts
// of its block may leave in one plan.
const maxRemovedName = "max_removed"

// MaxRemoved is how many hosts of a block may leave in one plan: a number, or a share of
// those that the state has.
type MaxRemoved struct {
	Number, Percent int
	// Known is false when it depends on something that is not known yet.
	Known bool
	Range hcl.Range
}

// decodeHostLifecycle returns the expression of max_removed, nil without any.
func decodeHostLifecycle(blocks hcl.Blocks, times repetition) (hcl.Expression, hcl.Diagnostics) {
	if len(blocks) == 0 {
		return nil, nil
	}
	if len(blocks) > 1 {
		return nil, hcl.Diagnostics{duplicate("The lifecycle of this host", blocks[1].DefRange, blocks[0].DefRange)}
	}
	attributes, diags := blocks[0].Body.JustAttributes()
	for _, attribute := range inFileOrder(attributes) {
		if attribute.Name != maxRemovedName {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError, Summary: "Unsupported setting", Detail: fmt.Sprintf("The lifecycle of a host only has %s, not %s.", maxRemovedName, attribute.Name), Subject: &attribute.NameRange,
			})
		}
	}
	limit := attributes[maxRemovedName]
	if diags.HasErrors() || limit == nil {
		return nil, diags
	}
	if len(times.expressions()) == 0 {
		return nil, append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError, Summary: "Useless " + maxRemovedName, Detail: "This host is declared once: only a block with for_each or count can lose some of its hosts.", Subject: &limit.NameRange,
		})
	}
	for _, reference := range limit.Expr.Variables() {
		if name := reference.RootName(); name == "each" || name == "count" {
			return nil, append(diags, invalid(limit.Expr, fmt.Sprintf("%s is for the whole block, also when it has no host left: it cannot use %s.", maxRemovedName, name))...)
		}
	}
	return limit.Expr, diags
}

// evaluateMaxRemoved reads the limit of a block, whatever the number of its hosts.
func evaluateMaxRemoved(known scope, expr hcl.Expression) (MaxRemoved, hcl.Diagnostics) {
	limit := MaxRemoved{Range: expr.Range()}
	value, diags := known.of(expr)
	if !diags.HasErrors() {
		value, diags = convertTo(value, cty.String, expr)
	}
	if !diags.HasErrors() {
		value, diags = shown(value, expr)
	}
	if diags.HasErrors() || !value.IsKnown() {
		return limit, diags
	}
	text := ""
	if !value.IsNull() {
		text = value.AsString()
	}
	digits, isShare := strings.CutSuffix(text, "%")
	number, err := strconv.ParseUint(digits, 10, 31)
	if err != nil || isShare && number > 100 {
		return limit, append(diags, invalid(expr, maxRemovedName+` is a number of hosts, such as 2, or a share of them, from "0%" to "100%".`)...)
	}
	if limit.Known = true; isShare {
		limit.Percent = int(number)
	} else {
		limit.Number = int(number)
	}
	return limit, diags
}
