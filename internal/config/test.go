// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// TestDirectory is the directory of the tests of a configuration.
const TestDirectory = "tests"

// Tests are the tests of a configuration.
type Tests struct {
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	// List holds the tests, in the order of the files and of their blocks.
	List []*Test
}

// Test gives values to a configuration and checks what comes out of it. No
// machine is reached.
type Test struct {
	Name string
	// File is the path of the file, from the directory of the tests.
	File  string
	Range hcl.Range

	dir    string
	parser *hclparse.Parser
	// hosts are the blocks of the hosts of the file: names and addresses to give
	// to the configuration.
	hosts     []*hcl.Block
	variables hcl.Attributes
	asserts   []assertion
	// expected is a part of the error that the configuration must have, empty
	// when it must have none.
	expected string
}

type assertion struct {
	condition, message hcl.Expression
}

var testFileSchema = &hcl.BodySchema{
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "variables"},
		{Type: "host", LabelNames: []string{"name"}},
		{Type: "run", LabelNames: []string{"name"}},
	},
}

var runSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "expect_error"}},
	Blocks:     []hcl.BlockHeaderSchema{{Type: "variables"}, {Type: "assert"}},
}

var assertSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "condition", Required: true}, {Name: "error_message"}},
}

// LoadTests reads the tests of the configuration of a directory. The result is
// never nil: its files give the source of the diagnostics.
func LoadTests(dir string) (*Tests, hcl.Diagnostics) {
	parser := hclparse.NewParser()
	tests := &Tests{Files: parser.Files()}
	paths, diags := list(filepath.Join(dir, TestDirectory))
	for _, path := range paths {
		file, fileDiags := parser.ParseHCLFile(path)
		diags = append(diags, fileDiags...)
		if fileDiags.HasErrors() {
			continue
		}
		found, testDiags := decodeTests(file.Body)
		diags = append(diags, testDiags...)
		for _, test := range found {
			test.File, test.dir, test.parser = filepath.Base(path), dir, parser
		}
		tests.List = append(tests.List, found...)
	}
	if !diags.HasErrors() && len(tests.List) == 0 {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "No test",
			Detail:   "The files of " + filepath.Join(dir, TestDirectory) + " have no run block.",
		})
	}
	return tests, diags
}

// decodeTests decodes the tests of a file, which share its hosts and its
// variables.
func decodeTests(body hcl.Body) ([]*Test, hcl.Diagnostics) {
	content, diags := body.Content(testFileSchema)
	shared, sharedDiags := decodeValues(content.Blocks)
	diags = append(diags, sharedDiags...)
	var hosts []*hcl.Block
	var tests []*Test
	names := map[string]hcl.Range{}
	for _, block := range content.Blocks {
		if block.Type == "variables" {
			continue
		}
		if labelDiags := checkLabels(block); labelDiags.HasErrors() {
			diags = append(diags, labelDiags...)
			continue
		}
		if block.Type == "host" {
			hosts = append(hosts, block)
			continue
		}
		test, testDiags := decodeTest(block, shared)
		diags = append(diags, testDiags...)
		if previous, ok := names[test.Name]; ok {
			diags = append(diags, duplicate("run."+test.Name, test.Range, previous))
		}
		names[test.Name] = test.Range
		tests = append(tests, test)
	}
	for _, test := range tests {
		test.hosts = hosts
	}
	return tests, diags
}

func decodeTest(block *hcl.Block, shared hcl.Attributes) (*Test, hcl.Diagnostics) {
	test := &Test{Name: block.Labels[0], Range: block.DefRange, variables: maps.Clone(shared)}
	content, diags := block.Body.Content(runSchema)
	own, ownDiags := decodeValues(content.Blocks)
	diags = append(diags, ownDiags...)
	maps.Copy(test.variables, own)
	for _, inner := range content.Blocks.OfType("assert") {
		asserted, assertDiags := inner.Body.Content(assertSchema)
		diags = append(diags, assertDiags...)
		if assertDiags.HasErrors() {
			continue
		}
		check := assertion{condition: asserted.Attributes["condition"].Expr}
		if attribute, ok := asserted.Attributes["error_message"]; ok {
			check.message = attribute.Expr
		}
		test.asserts = append(test.asserts, check)
	}
	if attribute, ok := content.Attributes["expect_error"]; ok {
		value, valueDiags := attribute.Expr.Value(nil)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.String, attribute.Expr)
		}
		switch {
		case valueDiags.HasErrors():
			diags = append(diags, valueDiags...)
		case value.IsNull() || value.AsString() == "":
			diags = append(diags, invalid(attribute.Expr, "This is a part of the error, which cannot be empty.")...)
		case len(test.asserts) > 0:
			diags = append(diags, invalid(attribute.Expr, "A configuration with an error has no value to check: use expect_error or assert, not both.")...)
		default:
			test.expected = value.AsString()
		}
	}
	return test, diags
}

// decodeValues returns the values of the variables blocks.
func decodeValues(blocks hcl.Blocks) (hcl.Attributes, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	all := hcl.Attributes{}
	for _, block := range blocks.OfType("variables") {
		attributes, attributeDiags := block.Body.JustAttributes()
		diags = append(diags, attributeDiags...)
		for _, name := range slices.Sorted(maps.Keys(attributes)) {
			if previous, ok := all[name]; ok {
				diags = append(diags, duplicate(name, attributes[name].NameRange, previous.NameRange))
				continue
			}
			all[name] = attributes[name]
		}
	}
	return all, diags
}

// Run runs the test and returns why it fails, nothing when it passes. The
// function check gives the errors of a configuration that this package does
// not know.
func (t *Test) Run(check func(*Config) hcl.Diagnostics) hcl.Diagnostics {
	diags := t.run(check)
	if t.expected == "" {
		return diags
	}
	for _, diagnostic := range diags {
		if diagnostic.Severity == hcl.DiagError && strings.Contains(diagnostic.Summary+": "+diagnostic.Detail, t.expected) {
			return nil
		}
	}
	missing := &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Error not found",
		Detail:   fmt.Sprintf("The configuration must have an error with %q. It has none.", t.expected),
		Subject:  t.Range.Ptr(),
	}
	if diags.HasErrors() {
		missing.Detail = fmt.Sprintf("The configuration must have an error with %q. It has others.", t.expected)
	}
	return append(hcl.Diagnostics{missing}, diags...)
}

// run calls the configuration as a module, from one that only has the hosts of
// the test.
func (t *Test) run(check func(*Config) hcl.Diagnostics) hcl.Diagnostics {
	from := &Config{dir: t.dir, parser: t.parser, Files: t.parser.Files(), Hosts: map[string]*Host{}}
	var diags hcl.Diagnostics
	for _, block := range t.hosts {
		diags = append(diags, from.decodeHost(block)...)
	}
	if diags.HasErrors() {
		return diags
	}
	r := newResolver(from, caller{})
	r.nodes["run "+t.Name] = node{
		declared:    t.Range,
		expressions: expressions(t.variables),
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			return cty.DynamicVal, t.call(r, known, check)
		},
	}
	return r.run()
}

func (t *Test) call(r *resolver, known scope, check func(*Config) hcl.Diagnostics) hcl.Diagnostics {
	tested, diags := read(t.parser, t.dir)
	if diags.HasErrors() {
		return diags
	}
	given := caller{hosts: map[string]string{}, inherited: map[string][]string{}}
	block := &Module{Name: t.Name, Attributes: t.variables, Range: t.Range}
	if diags = append(diags, r.give(block, tested, given, known)...); diags.HasErrors() {
		return diags
	}
	inner := newResolver(tested, given)
	if diags = append(diags, inner.run()...); diags.HasErrors() {
		return diags
	}
	for _, name := range given.hosts {
		if own, ok := tested.Hosts[name]; ok && own != r.Hosts[name] {
			return append(diags, duplicate(own.Address(), r.Hosts[name].Range, own.Range))
		}
		tested.Hosts[name] = r.Hosts[name]
	}
	if diags = append(diags, check(tested)...); diags.HasErrors() {
		return diags
	}
	outputs := map[string]cty.Value{}
	for name := range tested.Outputs {
		outputs[name] = inner.known.values[outputNode(name)]
	}
	inside := inner.known.with(map[string]cty.Value{"output": cty.ObjectVal(outputs)})
	for _, one := range t.asserts {
		diags = append(diags, inner.assert(one, inside)...)
	}
	return diags
}

// assert checks a condition on the values of the declarations.
func (r *resolver) assert(one assertion, known scope) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, expr := range []hcl.Expression{one.condition, one.message} {
		if expr == nil {
			continue
		}
		for _, reference := range expr.Variables() {
			if _, ok := known.local[reference.RootName()]; ok {
				continue
			}
			address, ok := target(reference)
			if !ok {
				diags = append(diags, invalidReference(reference.SourceRange()))
			} else if _, ok := r.nodes[address]; !ok {
				diags = append(diags, noInstance(address, reference.SourceRange())...)
			}
		}
	}
	if diags.HasErrors() {
		return diags
	}
	value, diags := known.of(one.condition)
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
		text, textDiags := known.of(one.message)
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
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Assertion failed",
		Detail:   detail + known.describe(one.condition),
		Subject:  one.condition.Range().Ptr(),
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
