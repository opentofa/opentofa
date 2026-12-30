// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/graph"
)

// Stack is a list of configurations, its units, that each have their state and
// that give values to each other.
type Stack struct {
	Dir string
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	// Backend is where the states are, nil for this computer.
	Backend *Backend
	// Clear tells that the states are not encrypted.
	Clear bool
	Units map[string]*Unit
	// Order holds the names of the units, each one after those it depends on.
	Order []string

	locals cty.Value
	reader *reader
	trust  map[string]trust
}

// Unit is a configuration of a stack.
type Unit struct {
	Name string
	// Dir is the directory of the configuration, which several units can share.
	Dir   string
	Range hcl.Range
	// Dependencies holds the names of the units that it depends on directly: those of
	// its block, and those that its configuration reads.
	Dependencies []string

	inputs hcl.Expression
	// reads holds the names of the outputs that it uses, by the name of their unit. The
	// empty name stands for all of them.
	reads map[string]map[string]bool
}

// Reads returns the names of the outputs of another unit that the unit uses, or tells
// that all of them count.
func (u *Unit) Reads(other string) (names []string, all bool) {
	return slices.Sorted(maps.Keys(u.reads[other])), u.reads[other][""]
}

func (u *Unit) read(other, output string) {
	if u.reads == nil {
		u.reads = map[string]map[string]bool{}
	}
	if u.reads[other] == nil {
		u.reads[other] = map[string]bool{}
	}
	u.reads[other][output] = true
}

// outputOf returns the name of the output that a reference to unit.NAME uses, empty when
// it may use any of them.
func outputOf(reference hcl.Traversal) string {
	if len(reference) < 3 {
		return ""
	}
	attribute, _ := reference[2].(hcl.TraverseAttr)
	return attribute.Name
}

// Address returns the address of the unit.
func (u *Unit) Address() string { return "unit." + u.Name }

var stackSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
	{Type: "locals"}, stateHeader, trustHeader, {Type: "unit", LabelNames: []string{"name"}},
}}

// ReadStack reads the stack of a directory. It is nil when no file of the
// directory has a unit: it is then an ordinary configuration, whose mistakes are
// not reported here.
func ReadStack(dir string) (*Stack, hcl.Diagnostics) {
	files := newReader()
	paths, diags := files.list(dir)
	if diags.HasErrors() {
		return nil, nil
	}
	found := false
	for _, path := range paths {
		file, fileDiags := files.ParseHCLFile(path)
		diags = append(diags, fileDiags...)
		if file == nil || file.Body == nil {
			continue
		}
		content, _, _ := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "unit", LabelNames: []string{"name"}}}})
		found = found || len(content.Blocks) > 0
	}
	if !found {
		return nil, nil
	}
	stack := &Stack{Dir: dir, Files: files.Files(), Units: map[string]*Unit{}, reader: files, trust: map[string]trust{}}
	if diags.HasErrors() {
		return stack, diags
	}
	var states hcl.Blocks
	locals := &Config{Locals: map[string]*Local{}}
	for _, path := range paths {
		content, contentDiags := stack.Files[path].Body.Content(stackSchema)
		diags = append(diags, contentDiags...)
		for _, block := range content.Blocks {
			switch block.Type {
			case "locals":
				diags = append(diags, locals.decodeLocals(block)...)
			case "state":
				states = append(states, block)
			case trustHeader.Type:
				diags = append(diags, decodeTrust(block, dir, stack.trust)...)
			case "unit":
				diags = append(diags, stack.decodeUnit(block)...)
			}
		}
	}
	place, stateDiags := decodeBackends(states)
	stack.Backend, stack.Clear = place.Backend, place.Clear
	if diags = append(diags, stateDiags...); diags.HasErrors() {
		return stack, diags
	}
	if diags = append(diags, stack.setLocals(locals.Locals)...); diags.HasErrors() {
		return stack, diags
	}
	for _, name := range slices.Sorted(maps.Keys(stack.Units)) {
		diags = append(diags, stack.checkSource(stack.Units[name])...)
		diags = append(diags, stack.addRead(stack.Units[name])...)
	}
	return stack, append(diags, stack.sort()...)
}

func (s *Stack) decodeUnit(block *hcl.Block) hcl.Diagnostics {
	unit := &Unit{Name: block.Labels[0], Range: block.DefRange}
	if !hclsyntax.ValidIdentifier(unit.Name) {
		return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid name", Detail: "The name of a unit has letters, digits, dashes and underscores, and starts with a letter.", Subject: &block.LabelRanges[0]}}
	}
	if previous, ok := s.Units[unit.Name]; ok {
		return hcl.Diagnostics{duplicate(unit.Address(), unit.Range, previous.Range)}
	}
	content, diags := block.Body.Content(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{
		{Name: "source", Required: true}, {Name: "inputs"}, {Name: "depends_on"},
	}})
	if source, ok := content.Attributes["source"]; ok {
		path, pathDiags := otherDirectory(source.Expr, "The source of a unit")
		diags = append(diags, pathDiags...)
		unit.Dir = filepath.Join(s.Dir, path)
	}
	depends := map[string]bool{}
	if inputs, ok := content.Attributes["inputs"]; ok {
		unit.inputs = inputs.Expr
		for _, reference := range inputs.Expr.Variables() {
			if name, ok := memberOf(reference, "unit"); ok {
				depends[name] = true
				unit.read(name, outputOf(reference))
			} else if _, ok := memberOf(reference, "local"); !ok {
				diags = append(diags, unknownReference(reference, "The inputs of a unit use local.NAME, and unit.NAME.OUTPUT for the outputs of another unit."))
			}
		}
	}
	if list, ok := content.Attributes["depends_on"]; ok {
		items, listDiags := hcl.ExprList(list.Expr)
		diags = append(diags, listDiags...)
		for _, item := range items {
			reference, itemDiags := hcl.AbsTraversalForExpr(item)
			name, ok := memberOf(reference, "unit")
			if itemDiags.HasErrors() || !ok || len(reference) != 2 {
				diags = append(diags, invalid(item, "This is a list of units, such as unit.network.")...)
				continue
			}
			depends[name] = true
		}
	}
	unit.Dependencies = slices.Sorted(maps.Keys(depends))
	s.Units[unit.Name] = unit
	return diags
}

// memberOf returns NAME for a reference to ROOT.NAME.
func memberOf(reference hcl.Traversal, root string) (string, bool) {
	if len(reference) < 2 || reference.IsRelative() || reference.RootName() != root {
		return "", false
	}
	attribute, ok := reference[1].(hcl.TraverseAttr)
	return attribute.Name, ok
}

func unknownReference(reference hcl.Traversal, detail string) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown reference", Detail: detail, Subject: reference.SourceRange().Ptr()}
}

func (s *Stack) setLocals(locals map[string]*Local) hcl.Diagnostics {
	var diags hcl.Diagnostics
	order := graph.New()
	for name, local := range locals {
		order.Add(name)
		for _, reference := range local.Expr.Variables() {
			other, ok := memberOf(reference, "local")
			if _, declared := locals[other]; !ok || !declared {
				diags = append(diags, unknownReference(reference, "The locals of a stack only use other locals, which must be declared."))
				continue
			}
			order.Add(name, other)
		}
	}
	if diags.HasErrors() {
		return diags
	}
	names, err := order.Order()
	if err != nil {
		return cycleOf(err, func(name string) *hcl.Range { return locals[name].Range.Ptr() })
	}
	values := map[string]cty.Value{}
	for _, name := range names {
		value, valueDiags := locals[name].Expr.Value(s.context(map[string]cty.Value{"local": cty.ObjectVal(values)}))
		diags = append(diags, valueDiags...)
		values[name] = value
	}
	s.locals = cty.ObjectVal(values)
	return diags
}

func cycleOf(err error, position func(name string) *hcl.Range) hcl.Diagnostics {
	diagnostic := &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Dependency cycle", Detail: err.Error() + "."}
	var cycle *graph.CycleError
	if errors.As(err, &cycle) {
		diagnostic.Subject = position(cycle.Nodes[0])
	}
	return hcl.Diagnostics{diagnostic}
}

func (s *Stack) context(variables map[string]cty.Value) *hcl.EvalContext {
	return &hcl.EvalContext{Variables: variables, Functions: functions(s.Dir, s.reader.text)}
}

func (s *Stack) sort() hcl.Diagnostics {
	var diags hcl.Diagnostics
	order := graph.New()
	for _, name := range slices.Sorted(maps.Keys(s.Units)) {
		unit := s.Units[name]
		for _, other := range unit.Dependencies {
			if s.Units[other] == nil {
				diags = append(diags, &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown reference", Detail: "unit." + other + " is not declared.", Subject: unit.Range.Ptr()})
			}
		}
		order.Add(name, unit.Dependencies...)
	}
	if diags.HasErrors() {
		return diags
	}
	var err error
	if s.Order, err = order.Order(); err != nil {
		return cycleOf(err, func(name string) *hcl.Range { return s.Units[name].Range.Ptr() })
	}
	return nil
}

// Inputs returns the values that a unit gets, given the outputs of those it
// depends on.
func (s *Stack) Inputs(unit *Unit, outputs map[string]map[string]RemoteOutput) (map[string]Given, hcl.Diagnostics) {
	if unit.inputs == nil {
		return nil, nil
	}
	units := map[string]cty.Value{}
	for _, name := range unit.Dependencies {
		units[name] = outputValues(outputs[name])
	}
	value, diags := unit.inputs.Value(s.context(map[string]cty.Value{"local": s.locals, "unit": cty.ObjectVal(units)}))
	if diags.HasErrors() {
		return nil, withoutValues(diags)
	}
	if value.IsMarked() || value.IsNull() || !value.IsKnown() || !value.Type().IsObjectType() && !value.Type().IsMapType() {
		return nil, invalid(unit.inputs, "The inputs are the values of the variables of the unit by name, such as { size = 2 }.")
	}
	given := map[string]Given{}
	for name, one := range value.AsValueMap() {
		given[name] = Given{Value: one, Range: unit.inputs.Range()}
	}
	return given, nil
}

// withoutValues removes the values from the text of diagnostics: the outputs of
// a unit may be sensitive.
func withoutValues(diags hcl.Diagnostics) hcl.Diagnostics {
	for _, diagnostic := range diags {
		diagnostic.EvalContext, diagnostic.Expression = nil, nil
	}
	return diags
}

// addRead adds to the dependencies of a unit the others whose outputs its configuration
// reads. Its other mistakes are told once it is loaded.
func (s *Stack) addRead(unit *Unit) hcl.Diagnostics {
	files := newReader()
	paths, diags := files.list(unit.Dir)
	if diags.HasErrors() {
		return nil
	}
	depends := map[string]bool{}
	for _, name := range unit.Dependencies {
		depends[name] = true
	}
	for _, path := range paths {
		file, _ := files.ParseHCLFile(path)
		if file == nil || file.Body == nil {
			continue
		}
		content, _, _ := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{remoteStateHeader}})
		for _, block := range content.Blocks {
			read, _, _ := block.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "unit"}}})
			attribute, ok := read.Attributes["unit"]
			if !ok {
				continue
			}
			name, nameDiags := unitName(attribute.Expr)
			if nameDiags.HasErrors() {
				continue
			}
			if s.Units[name] == nil {
				diags = append(diags, &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown reference", Detail: "unit." + name + ", which remote_state." + block.Labels[0] + " reads in " + path + ", is not declared.", Subject: unit.Range.Ptr()})
				continue
			}
			depends[name] = true
			unit.read(name, "")
		}
	}
	unit.Dependencies = slices.Sorted(maps.Keys(depends))
	return diags
}

// checkSource tells what is wrong with a configuration as a unit: the stack tells
// where its state is.
func (s *Stack) checkSource(unit *Unit) hcl.Diagnostics {
	place, _, diags := ReadBackend(unit.Dir)
	if diags.HasErrors() || !place.Declared {
		return nil
	}
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Two places for a state", Detail: unit.Dir + " has a state block. The units of a stack have theirs where the stack tells: remove it.", Subject: unit.Range.Ptr()}}
}
