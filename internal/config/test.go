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
// machine is reached, unless the test is loaded for some.
type Test struct {
	Name string
	// File is the path of the file, from the directory of the tests.
	File  string
	Range hcl.Range

	dir    string
	parser *reader
	// hosts are the blocks of the hosts of the file: names and addresses to give
	// to the configuration.
	hosts     []*hcl.Block
	variables hcl.Attributes
	asserts   []assertion
	// expected is a part of the error that the configuration must have, empty
	// when it must have none.
	expected string
	// applied tells that the test can be applied on machines.
	applied bool
	// inputs and values are those of the command, for the variables without a value in the
	// file.
	inputs map[string]string
	values map[string]Given
	// tested is the configuration of the last evaluation.
	tested *Config
}

// Give gives values to the variables that have none in the files of the tests: texts, and
// values that have their type.
func (t *Tests) Give(inputs map[string]string, values map[string]Given) {
	for _, one := range t.List {
		one.inputs, one.values = inputs, values
	}
}

// Tested returns the configuration that the test evaluated last, nil before that.
func (t *Test) Tested() *Config { return t.tested }

var testFileSchema = &hcl.BodySchema{
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "variables"},
		{Type: "host", LabelNames: []string{"name"}},
		{Type: "run", LabelNames: []string{"name"}},
	},
}

var runSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "expect_error"}, {Name: "apply"}},
	Blocks:     []hcl.BlockHeaderSchema{{Type: "variables"}, {Type: "assert"}},
}

// LoadTests reads the tests of the configuration of a directory. The result is
// never nil: its files give the source of the diagnostics.
func LoadTests(dir string) (*Tests, hcl.Diagnostics) { return LoadTestsIn(dir, TestDirectory) }

// LoadTestsIn is LoadTests for the tests of another directory, from the one of the
// configuration.
func LoadTestsIn(dir, directory string) (*Tests, hcl.Diagnostics) {
	parser := newReader()
	tests := &Tests{Files: parser.Files()}
	paths, diags := list(filepath.Join(dir, directory))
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
			Detail:   "The files of " + filepath.Join(dir, directory) + " have no run block.",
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
		one, assertDiags := decodeAssertion(inner)
		diags = append(diags, assertDiags...)
		if !assertDiags.HasErrors() {
			test.asserts = append(test.asserts, one)
		}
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
	if attribute, ok := content.Attributes["apply"]; ok {
		value, valueDiags := attribute.Expr.Value(nil)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.Bool, attribute.Expr)
		}
		switch {
		case valueDiags.HasErrors():
			diags = append(diags, valueDiags...)
		case value.IsNull():
			diags = append(diags, invalid(attribute.Expr, "This is true or false.")...)
		case value.True() && content.Attributes["expect_error"] != nil:
			diags = append(diags, invalid(attribute.Expr, "A configuration with an error is not applied: use expect_error or apply, not both.")...)
		default:
			test.applied = value.True()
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
func (t *Test) Run(engine Engine, check func(*Config) hcl.Diagnostics) hcl.Diagnostics {
	diags := t.run(engine, check)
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

// run evaluates the configuration, then checks it.
func (t *Test) run(engine Engine, check func(*Config) hcl.Diagnostics) hcl.Diagnostics {
	tested, diags := t.evaluate(engine, nil)
	if diags.HasErrors() {
		return diags
	}
	t.tested = tested
	if diags = append(diags, check(tested)...); diags.HasErrors() {
		return diags
	}
	return append(diags, t.Judge(tested)...)
}

// evaluate calls the configuration as a module, from one that only has the hosts of
// the test. The machines, by name of host, are nil when none is reached.
func (t *Test) evaluate(engine Engine, machines map[string]Machine) (*Config, hcl.Diagnostics) {
	from := &Config{dir: t.dir, parser: t.parser, Files: t.parser.Files(), Hosts: map[string]*Host{}}
	var diags hcl.Diagnostics
	for _, block := range t.hosts {
		diags = append(diags, from.decodeHost(block)...)
	}
	if diags.HasErrors() {
		return from, diags
	}
	if machines != nil {
		// The other hosts of the file need no machine.
		used := hostsIn(from.Hosts, expressions(t.variables))
		maps.DeleteFunc(from.Hosts, func(name string, _ *Host) bool { return !used[name] })
		from.machines = machines
	}
	tested := from
	r := newResolver(from, caller{engine: engine, sources: map[string]*Source{}, external: map[string]bool{}})
	r.nodes["run "+t.Name] = node{
		declared:    t.Range,
		expressions: expressions(t.variables),
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			for _, host := range r.Hosts {
				if machines != nil && host.Value == cty.NilVal {
					// Its error is already there.
					return cty.DynamicVal, nil
				}
			}
			var diags hcl.Diagnostics
			tested, diags = t.call(r, known, machines)
			return cty.DynamicVal, diags
		},
	}
	diags = r.run()
	return tested, diags
}

func (t *Test) call(r *resolver, known scope, machines map[string]Machine) (*Config, hcl.Diagnostics) {
	tested, diags := read(t.parser, t.dir)
	if diags.HasErrors() {
		return tested, diags
	}
	t.parser.begin(t.dir, tested.trust)
	given := caller{hosts: map[string]string{}, inherited: map[string][]string{}, behind: map[string][]string{}, engine: r.engine, sources: r.sources, external: r.external}
	attributes, givenDiags := t.given(tested)
	if diags = append(diags, givenDiags...); diags.HasErrors() {
		return tested, diags
	}
	block := &Module{Name: t.Name, Attributes: attributes, Range: t.Range}
	if diags = append(diags, r.give(block, tested, given, known)...); diags.HasErrors() {
		return tested, diags
	}
	if machines != nil {
		tested.Engine, tested.machines = r.engine, machines
		tested.again = func() (*Config, hcl.Diagnostics) { return t.Load(r.engine, machines) }
	}
	inner := newResolver(tested, given)
	tested.resolver = inner
	if diags = append(diags, inner.run()...); diags.HasErrors() {
		return tested, diags
	}
	for _, name := range given.hosts {
		if own, ok := tested.Hosts[name]; ok && own != r.Hosts[name] {
			return tested, append(diags, duplicate(own.Address(), r.Hosts[name].Range, own.Range))
		}
		tested.Hosts[name] = r.Hosts[name]
	}
	return tested, diags
}

// given returns the values of the variables: those of the file, then those of the command.
func (t *Test) given(tested *Config) (hcl.Attributes, hcl.Diagnostics) {
	all := maps.Clone(t.variables)
	if all == nil {
		all = hcl.Attributes{}
	}
	var diags hcl.Diagnostics
	add := func(name string, value cty.Value, at hcl.Range) {
		if _, ok := all[name]; !ok {
			all[name] = &hcl.Attribute{Name: name, Expr: hcl.StaticExpr(value, at), Range: at, NameRange: at}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(t.inputs)) {
		variable, ok := tested.Variables[name]
		if !ok {
			diags = append(diags, undeclared(name))
			continue
		}
		value, inputDiags := variable.read(t.inputs[name], t.parser.Files())
		if diags = append(diags, inputDiags...); !inputDiags.HasErrors() {
			add(name, value, t.Range)
		}
	}
	for name, one := range t.values {
		if _, ok := tested.Variables[name]; ok {
			add(name, one.Value, one.Range)
		}
	}
	return all, diags
}

// Judge checks the assertions of the test on its configuration. When the test can be
// applied, those whose value is only known then are left for that moment.
func (t *Test) Judge(tested *Config) hcl.Diagnostics {
	inner := tested.resolver
	outputs := map[string]cty.Value{}
	for name := range tested.Outputs {
		outputs[name] = inner.known.values[outputNode(name)]
	}
	inside := inner.known.with(map[string]cty.Value{"output": cty.ObjectVal(outputs)})
	var diags hcl.Diagnostics
	for _, one := range t.asserts {
		if t.applied && tested.machines == nil {
			if value, valueDiags := inside.of(one.condition); !valueDiags.HasErrors() && !value.IsKnown() {
				continue
			}
		}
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
	return known.judge(one, one.condition.Range(), "Assertion failed", true)
}
