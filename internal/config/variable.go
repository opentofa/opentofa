// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

// Variable is an input of the configuration.
type Variable struct {
	Name        string
	Description string
	// Type is the type of the value, cty.DynamicPseudoType when it is free.
	Type cty.Type
	// Default is the value of a variable that is not set, cty.NilVal when it
	// must be set.
	Default cty.Value
	Range   hcl.Range
}

// Address is the name of the variable in a reference.
func (v *Variable) Address() string { return "var." + v.Name }

// Local is a named value of the configuration.
type Local struct {
	Name  string
	Expr  hcl.Expression
	Value cty.Value
	Range hcl.Range
}

// Address is the name of the local value in a reference.
func (l *Local) Address() string { return "local." + l.Name }

var variableSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "type"},
		{Name: "default"},
		{Name: "description"},
	},
}

func (c *Config) decodeVariable(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(variableSchema)
	variable := &Variable{
		Name:    block.Labels[0],
		Type:    cty.DynamicPseudoType,
		Default: cty.NilVal,
		Range:   block.DefRange,
	}

	var defaults *typeexpr.Defaults
	if attribute, ok := content.Attributes["type"]; ok {
		constraint, typeDefaults, typeDiags := typeexpr.TypeConstraintWithDefaults(attribute.Expr)
		diags = append(diags, typeDiags...)
		if !typeDiags.HasErrors() {
			variable.Type, defaults = constraint, typeDefaults
		}
	}
	if attribute, ok := content.Attributes["default"]; ok {
		value, valueDiags := attribute.Expr.Value(nil)
		diags = append(diags, valueDiags...)
		if !valueDiags.HasErrors() {
			if defaults != nil && !value.IsNull() {
				value = defaults.Apply(value)
			}
			value, valueDiags = convertTo(value, variable.Type, attribute.Expr)
			diags = append(diags, valueDiags...)
		}
		variable.Default = value
	}
	if attribute, ok := content.Attributes["description"]; ok {
		value, valueDiags := attribute.Expr.Value(nil)
		diags = append(diags, valueDiags...)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.String, attribute.Expr)
			diags = append(diags, valueDiags...)
			if !valueDiags.HasErrors() && !value.IsNull() {
				variable.Description = value.AsString()
			}
		}
	}

	if previous, ok := c.Variables[variable.Name]; ok {
		return append(diags, duplicate(variable.Address(), variable.Range, previous.Range))
	}
	c.Variables[variable.Name] = variable
	return diags
}

func (c *Config) decodeLocals(block *hcl.Block) hcl.Diagnostics {
	attributes, diags := block.Body.JustAttributes()
	for name, attribute := range attributes {
		local := &Local{Name: name, Expr: attribute.Expr, Range: attribute.NameRange}
		if previous, ok := c.Locals[name]; ok {
			diags = append(diags, duplicate(local.Address(), local.Range, previous.Range))
			continue
		}
		c.Locals[name] = local
	}
	return diags
}

// convertTo converts the value of an expression to a type. The result is an
// unknown value of that type when it cannot be converted.
func convertTo(value cty.Value, ty cty.Type, expr hcl.Expression) (cty.Value, hcl.Diagnostics) {
	converted, err := convert.Convert(value, ty)
	if err != nil {
		return cty.UnknownVal(ty), hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Invalid value",
			Detail:   "The value does not have the expected type: " + err.Error() + ".",
			Subject:  expr.Range().Ptr(),
		}}
	}
	return converted, nil
}
