// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// Output is a value that the configuration gives once it is applied.
type Output struct {
	Name        string
	Description string
	// Sensitive tells that the value must not be shown.
	Sensitive bool
	Expr      hcl.Expression
	// Value is the value, without the marks of what is sensitive.
	Value      cty.Value
	Range      hcl.Range
	conditions conditions
	// Needs holds the addresses of the resources and of the data sources that it comes
	// from, directly or through other declarations.
	Needs []string
}

// Address is the name of the output in the messages. Nothing refers to it.
func (o *Output) Address() string { return "output." + o.Name }

var outputSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "value", Required: true},
		{Name: "description"},
		{Name: "sensitive"},
	},
	Blocks: []hcl.BlockHeaderSchema{{Type: precondition}},
}

func (c *Config) decodeOutput(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(outputSchema)
	output := &Output{Name: block.Labels[0], Value: cty.DynamicVal, Range: block.DefRange}
	if attribute, ok := content.Attributes["value"]; ok {
		output.Expr = attribute.Expr
	}
	var labelDiags, conditionDiags hcl.Diagnostics
	output.conditions, conditionDiags = decodeConditions(content.Blocks)
	diags = append(diags, conditionDiags...)
	output.Description, output.Sensitive, labelDiags = decodeDescription(content.Attributes)
	diags = append(diags, labelDiags...)
	if previous, ok := c.Outputs[output.Name]; ok {
		return append(diags, duplicate(output.Address(), output.Range, previous.Range))
	}
	c.Outputs[output.Name] = output
	return diags
}

// decodeDescription decodes the arguments that variables and outputs share.
func decodeDescription(attributes hcl.Attributes) (description string, sensitive bool, diags hcl.Diagnostics) {
	constant := func(name string, ty cty.Type) (cty.Value, bool) {
		attribute, ok := attributes[name]
		if !ok {
			return cty.NilVal, false
		}
		value, valueDiags := attribute.Expr.Value(nil)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, ty, attribute.Expr)
		}
		diags = append(diags, valueDiags...)
		return value, !valueDiags.HasErrors() && !value.IsNull()
	}
	if value, ok := constant("description", cty.String); ok {
		description = value.AsString()
	}
	if value, ok := constant("sensitive", cty.Bool); ok {
		sensitive = value.True()
	}
	return description, sensitive, diags
}

func (o *Output) evaluate(known scope) (cty.Value, hcl.Diagnostics) {
	value, diags := known.of(o.Expr)
	if diags.HasErrors() {
		return value, diags
	}
	if IsSensitive(value) && !o.Sensitive {
		return cty.DynamicVal, append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Sensitive value",
			Detail:   o.Address() + " uses a sensitive value: it needs sensitive = true.",
			Subject:  o.Expr.Range().Ptr(),
		})
	}
	o.Value, _ = value.UnmarkDeep()
	if o.Sensitive {
		// The caller of a module cannot show it either.
		value = value.Mark(sensitive)
	}
	return value, diags
}
