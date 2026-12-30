// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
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
	// Sensitive tells that the value must not be shown.
	Sensitive bool
	// Input is the value given to the variable, cty.NilVal when it has none.
	Input cty.Value
	Range hcl.Range

	optional *typeexpr.Defaults
	// host tells that the value is a host, which a resource can use as its own.
	host bool
	// validations are the conditions on the value.
	validations []assertion
	// given is where the caller of the module gives the value.
	given *hcl.Range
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
		{Name: "sensitive"},
	},
	Blocks: []hcl.BlockHeaderSchema{{Type: "validation"}},
}

type mark string

// sensitive marks the values that must not be shown. What is computed from
// one is marked too.
const sensitive = mark("sensitive")

// IsSensitive tells whether a value, or a part of it, must not be shown.
func IsSensitive(value cty.Value) bool { return value.ContainsMarked() }

func (c *Config) decodeVariable(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(variableSchema)
	variable := &Variable{
		Name:    block.Labels[0],
		Type:    cty.DynamicPseudoType,
		Default: cty.NilVal,
		Input:   cty.NilVal,
		Range:   block.DefRange,
	}

	if attribute, ok := content.Attributes["type"]; ok && hcl.ExprAsKeyword(attribute.Expr) == "host" {
		variable.host = true
		if value, ok := content.Attributes["default"]; ok {
			diags = append(diags, invalid(value.Expr, "A host has no default: the caller of the module gives it.")...)
			delete(content.Attributes, "default")
		}
	} else if ok {
		constraint, typeDefaults, typeDiags := typeexpr.TypeConstraintWithDefaults(attribute.Expr)
		diags = append(diags, typeDiags...)
		if !typeDiags.HasErrors() {
			variable.Type, variable.optional = constraint, typeDefaults
		}
	}
	if attribute, ok := content.Attributes["default"]; ok {
		value, valueDiags := attribute.Expr.Value(nil)
		diags = append(diags, valueDiags...)
		if !valueDiags.HasErrors() {
			value, valueDiags = variable.convert(value, attribute.Expr)
			diags = append(diags, valueDiags...)
		}
		variable.Default = value
	}
	var descriptionDiags hcl.Diagnostics
	variable.Description, variable.Sensitive, descriptionDiags = decodeDescription(content.Attributes)
	diags = append(diags, descriptionDiags...)

	for _, inner := range content.Blocks {
		one, oneDiags := decodeAssertion(inner)
		diags = append(diags, oneDiags...)
		if oneDiags.HasErrors() {
			continue
		}
		for _, expr := range []hcl.Expression{one.condition, one.message} {
			if expr == nil {
				continue
			}
			for _, reference := range expr.Variables() {
				if name, _ := target(reference); name != variable.Address() {
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid reference",
						Detail:   "The validation of a variable only refers to its value, " + variable.Address() + ".",
						Subject:  reference.SourceRange().Ptr(),
					})
				}
			}
		}
		variable.validations = append(variable.validations, one)
	}
	if previous, ok := c.Variables[variable.Name]; ok {
		return append(diags, duplicate(variable.Address(), variable.Range, previous.Range))
	}
	c.Variables[variable.Name] = variable
	return diags
}

// environmentPrefix starts the names of the environment variables that give a
// value to a variable. Unlike an option, they are not seen by other users.
const environmentPrefix = "TOFA_VAR_"

// setInputs gives the variables their inputs, or else those of the
// environment. The text is the value itself
// for a string or a variable without type, and an HCL expression for the
// other types.
func (c *Config) setInputs(inputs map[string]string) hcl.Diagnostics {
	var diags hcl.Diagnostics
	all := map[string]string{}
	maps.Copy(all, inputs)
	for name := range c.Variables {
		_, given := inputs[name]
		if _, ok := c.values[name]; ok {
			continue
		}
		if text, ok := os.LookupEnv(environmentPrefix + name); ok && !given && c.parser.saved == nil {
			all[name] = text
		}
	}
	c.inputs = all
	for _, name := range slices.Sorted(maps.Keys(all)) {
		variable, ok := c.Variables[name]
		if !ok {
			diags = append(diags, undeclared(name))
			continue
		}
		value, inputDiags := variable.read(all[name], c.Files)
		if !inputDiags.HasErrors() {
			variable.Input = value
		}
		diags = append(diags, inputDiags...)
	}
	return diags
}

func undeclared(name string) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown variable", Detail: "A value is given to var." + name + ", which is not declared."}
}

// read returns the value of a text that is given to a variable. The files get the text, which
// the diagnostics show, unless it is sensitive.
func (v *Variable) read(text string, files map[string]*hcl.File) (value cty.Value, diags hcl.Diagnostics) {
	if v.Type == cty.String || v.Type == cty.DynamicPseudoType {
		return cty.StringVal(text), nil
	}
	source := "value of " + v.Address()
	files[source] = &hcl.File{Bytes: []byte(text)}
	expr, diags := hclsyntax.ParseExpression([]byte(text), source, hcl.InitialPos)
	if !diags.HasErrors() {
		if value, diags = expr.Value(nil); !diags.HasErrors() {
			value, diags = v.convert(value, expr)
		}
	}
	if diags.HasErrors() && v.Sensitive {
		// The other messages show the text.
		delete(files, source)
		diags = hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Invalid value",
			Detail:   "The value given to " + v.Address() + " does not have the type of the variable. It is sensitive and is not shown.",
		}}
	}
	return value, diags
}

// setValues gives the variables their values.
func (c *Config) setValues() hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(c.values)) {
		given := c.values[name]
		variable, ok := c.Variables[name]
		problem := ""
		if !ok && given.isFromFile {
			// It is only told once.
			delete(c.values, name)
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagWarning,
				Summary:  "Value for a variable that is not declared",
				Detail:   "The file gives a value to var." + name + ", which nothing declares.",
				Subject:  given.Range.Ptr(),
			})
			continue
		}
		switch {
		case !ok:
			problem = "A value is given to var." + name + ", which is not declared in " + c.dir + "."
		case IsSensitive(given.Value) && !variable.Sensitive:
			problem = "A sensitive value is given to var." + name + ", which needs sensitive = true."
		}
		if problem != "" {
			diags = append(diags, &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid value", Detail: problem, Subject: given.Range.Ptr()})
			continue
		}
		value, _ := given.Value.UnmarkDeep()
		value, valueDiags := variable.convert(value, hcl.StaticExpr(value, given.Range))
		if valueDiags.HasErrors() && variable.Sensitive {
			valueDiags = invalid(hcl.StaticExpr(value, given.Range), "The value given to var."+name+" does not have the type of the variable. It is sensitive and is not shown.")
		}
		variable.Input = value
		diags = append(diags, valueDiags...)
	}
	return diags
}

// convert converts a value to the type of the variable, with the defaults of
// its optional attributes.
func (v *Variable) convert(value cty.Value, expr hcl.Expression) (cty.Value, hcl.Diagnostics) {
	if v.optional != nil && !value.IsNull() {
		value = v.optional.Apply(value)
	}
	return convertTo(value, v.Type, expr)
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

// withoutSecrets removes the source of the diagnostics that would show the
// default of a sensitive variable, whose position goes to the text, and the error
// of a function that was given something sensitive: it may repeat it.
func (c *Config) withoutSecrets(diags hcl.Diagnostics) hcl.Diagnostics {
	for _, diagnostic := range diags {
		call, ok := hcl.DiagnosticExtra[hclsyntax.FunctionCallDiagExtra](diagnostic)
		if ok && call.FunctionCallError() != nil && usesSensitive(diagnostic) {
			diagnostic.Detail = fmt.Sprintf("The function %s failed. Its error is not shown, because the function uses a sensitive value.", call.CalledFunctionName())
		}
		if diagnostic.Subject == nil || c.Files[diagnostic.Subject.Filename] == nil {
			continue
		}
		for _, block := range blocksOf(c.Files[diagnostic.Subject.Filename]) {
			attribute, ok := block.Body.Attributes["sensitive"]
			if block.Type != "variable" || !ok || !showsValue(diagnostic, block) {
				continue
			}
			if value, valueDiags := attribute.Expr.Value(nil); !valueDiags.HasErrors() && value.RawEquals(cty.False) {
				continue
			}
			diagnostic.Detail = fmt.Sprintf("At %s, in a sensitive variable: %s", diagnostic.Subject, diagnostic.Detail)
			diagnostic.Subject, diagnostic.Context = nil, nil
			break
		}
	}
	return diags
}

// usesSensitive tells whether the expression of a diagnostic refers to something
// sensitive.
func usesSensitive(diagnostic *hcl.Diagnostic) bool {
	if diagnostic.Expression == nil || diagnostic.EvalContext == nil {
		return true
	}
	// The elements of a for are not marked when their list is: all that the whole
	// expression refers to counts then.
	if outside := diagnostic.EvalContext.Parent(); outside != nil {
		for outside.Parent() != nil {
			outside = outside.Parent()
		}
		for _, value := range outside.Variables {
			if value.ContainsMarked() {
				return true
			}
		}
	}
	return slices.ContainsFunc(diagnostic.Expression.Variables(), func(reference hcl.Traversal) bool {
		value, diags := reference.TraverseAbs(diagnostic.EvalContext)
		return diags.HasErrors() || value.ContainsMarked()
	})
}

// showsValue tells whether the lines that a diagnostic shows have the default of
// a variable, its type, which has those of its attributes, or a validation, which
// may hold the same value.
func showsValue(diagnostic *hcl.Diagnostic, block *hclsyntax.Block) bool {
	var held []hcl.Range
	for _, name := range []string{"default", "type"} {
		if attribute, ok := block.Body.Attributes[name]; ok {
			held = append(held, attribute.SrcRange)
		}
	}
	for _, inner := range block.Body.Blocks {
		held = append(held, inner.Range())
	}
	for _, shown := range []*hcl.Range{diagnostic.Subject, diagnostic.Context} {
		if shown != nil && slices.ContainsFunc(held, func(one hcl.Range) bool {
			return one.Filename == shown.Filename && one.Start.Line <= shown.End.Line && shown.Start.Line <= one.End.Line
		}) {
			return true
		}
	}
	return false
}
