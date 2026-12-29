// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// assertion is a condition that must be true, and what to say when it is not.
type assertion struct {
	condition, message hcl.Expression
}

var assertionSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "condition", Required: true}, {Name: "error_message"}},
}

func decodeAssertion(block *hcl.Block) (assertion, hcl.Diagnostics) {
	content, diags := block.Body.Content(assertionSchema)
	if diags.HasErrors() {
		return assertion{}, diags
	}
	one := assertion{condition: content.Attributes["condition"].Expr}
	if attribute, ok := content.Attributes["error_message"]; ok {
		one.message = attribute.Expr
	}
	return one, diags
}

// judge evaluates a condition whose references all have a value. A false one
// gives an error, which points to the subject. A test also gets the values; the
// one of a variable may be a secret that is refused.
func (s scope) judge(one assertion, subject hcl.Range, summary string, values bool) hcl.Diagnostics {
	value, diags := s.of(one.condition)
	if !diags.HasErrors() {
		value, diags = convertTo(value, cty.Bool, one.condition)
	}
	if diags.HasErrors() {
		return diags
	}
	value, _ = value.UnmarkDeep()
	if !value.IsKnown() || value.IsNull() {
		return invalid(one.condition, "A condition is true or false.")
	}
	if value.True() {
		return nil
	}
	detail := "The condition is false."
	if one.message != nil {
		text, textDiags := s.of(one.message)
		if !textDiags.HasErrors() {
			text, textDiags = convertTo(text, cty.String, one.message)
		}
		if !textDiags.HasErrors() {
			text, textDiags = shown(text, one.message)
		}
		if textDiags.HasErrors() {
			return textDiags
		}
		if text.IsKnown() && !text.IsNull() {
			detail = text.AsString()
		}
	}
	if values {
		detail += s.describe(one.condition)
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  summary,
		Detail:   detail,
		Subject:  &subject,
	}}
}

// longest is the number of characters shown of a value.
const longest = 300

// describe writes the values that an expression refers to, one per line.
func (s scope) describe(expr hcl.Expression) string {
	var text strings.Builder
	seen := map[string]bool{}
	for _, reference := range expr.Variables() {
		name := strings.TrimSpace(string(hclwrite.TokensForTraversal(reference).Bytes()))
		if seen[name] {
			continue
		}
		seen[name] = true
		value, diags := s.of(&hclsyntax.ScopeTraversalExpr{Traversal: reference, SrcRange: reference.SourceRange()})
		if diags.HasErrors() || !value.IsWhollyKnown() {
			continue
		}
		shown := "(sensitive value)"
		if !IsSensitive(value) {
			shown = string(hclwrite.Format(hclwrite.TokensForValue(value).Bytes()))
		}
		if runes := []rune(shown); len(runes) > longest {
			shown = string(runes[:longest]) + "..."
		}
		text.WriteString("\n" + name + " is " + shown)
	}
	return text.String()
}
