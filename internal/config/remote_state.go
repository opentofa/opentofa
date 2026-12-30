// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

var remoteStateHeader = hcl.BlockHeaderSchema{Type: "remote_state", LabelNames: []string{"name"}}

// RemoteState is the state of another configuration, whose outputs are read.
type RemoteState struct {
	Name string
	// Directory is the one of the other configuration, which tells where its state
	// is. It is empty when Backend tells it.
	Directory string
	Backend   *Backend
	// Unit is the name of a unit of the stack that has the configuration, empty when
	// the state is elsewhere.
	Unit string
	// Clear tells that the state in the Backend can be in clear.
	Clear bool
	Range hcl.Range
}

// Address is the name of the state in a reference.
func (s *RemoteState) Address() string { return "remote_state." + s.Name }

// RemoteOutput is an output of another configuration.
type RemoteOutput struct {
	Value     cty.Value
	Sensitive bool
}

// RemoteReader is an Engine that reads the states of other configurations.
type RemoteReader interface {
	// RemoteOutputs returns the outputs of a state by name. They are not known
	// when ok is false: nothing is to be reached.
	RemoteOutputs(source *RemoteState) (outputs map[string]RemoteOutput, ok bool, err error)
}

func (c *Config) decodeRemoteState(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(&hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "source"}, {Name: "unit"}},
		Blocks:     []hcl.BlockHeaderSchema{stateHeader},
	})
	remote := &RemoteState{Name: block.Labels[0], Range: block.DefRange}
	source, hasSource := content.Attributes["source"]
	unit, hasUnit := content.Attributes["unit"]
	ways := 0
	for _, given := range []bool{hasSource, hasUnit, len(content.Blocks) > 0} {
		if given {
			ways++
		}
	}
	if ways != 1 && !diags.HasErrors() {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid remote state",
			Detail:   "It has either a source, the directory of the other configuration, or a unit, the name of another one of the same stack, or a state block, which tells where its state is.",
			Subject:  block.DefRange.Ptr(),
		})
	}
	if _, inside := c.parser.rootOf(c.dir); inside {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Remote state in a module",
			Detail:   "A remote module does not read the state of another configuration: its caller gives it the outputs.",
			Subject:  block.DefRange.Ptr(),
		})
	}
	if hasSource {
		path, pathDiags := otherDirectory(source.Expr, "The source of a remote state")
		diags = append(diags, pathDiags...)
		remote.Directory = filepath.Join(c.dir, path)
	}
	if hasUnit {
		var unitDiags hcl.Diagnostics
		remote.Unit, unitDiags = unitName(unit.Expr)
		diags = append(diags, unitDiags...)
	}
	place, placeDiags := decodeBackends(content.Blocks)
	diags = append(diags, placeDiags...)
	remote.Backend, remote.Clear = place.Backend, place.Clear
	if place.Declared && place.Backend == nil && !placeDiags.HasErrors() {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid remote state",
			Detail:   "A state on this computer is given by its source, the directory of its configuration, which tells whether it is encrypted.",
			Subject:  content.Blocks[0].DefRange.Ptr(),
		})
	}
	if previous, ok := c.RemoteStates[remote.Name]; ok {
		return append(diags, duplicate(remote.Address(), remote.Range, previous.Range))
	}
	c.RemoteStates[remote.Name] = remote
	return diags
}

// unitName reads the name of a unit, before anything has a value: the order of the
// units depends on it.
func unitName(expr hcl.Expression) (string, hcl.Diagnostics) {
	value, diags := expr.Value(nil)
	if !diags.HasErrors() {
		value, diags = convertTo(value, cty.String, expr)
	}
	if diags.HasErrors() {
		return "", diags
	}
	if value.IsNull() || !hclsyntax.ValidIdentifier(value.AsString()) {
		return "", invalid(expr, "This is the name of another unit of the stack, such as \"network\" for unit.network.")
	}
	return value.AsString(), nil
}

// otherDirectory reads the path of another configuration, before anything has a
// value.
func otherDirectory(expr hcl.Expression, what string) (string, hcl.Diagnostics) {
	value, diags := expr.Value(nil)
	if !diags.HasErrors() {
		value, diags = convertTo(value, cty.String, expr)
	}
	if diags.HasErrors() {
		return "", diags
	}
	if value.IsNull() || !strings.HasPrefix(value.AsString(), "./") && !strings.HasPrefix(value.AsString(), "../") {
		return "", invalid(expr, what+" is the path of the directory of another configuration, which starts with ./ or ../ and from the one of this file.")
	}
	return value.AsString(), nil
}

// outputsOf reads the outputs of another configuration. They are unknown to an
// engine that reaches nothing.
func (r *resolver) outputsOf(remote *RemoteState) (cty.Value, hcl.Diagnostics) {
	if outputs, ok := r.parser.units[remote.Unit]; ok {
		return outputValues(outputs), nil
	}
	reader, ok := r.engine.(RemoteReader)
	if !ok {
		return cty.DynamicVal, nil
	}
	outputs, known, err := reader.RemoteOutputs(remote)
	if err != nil {
		return cty.DynamicVal, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Cannot read " + remote.Address(),
			Detail:   err.Error() + ".",
			Subject:  remote.Range.Ptr(),
		}}
	}
	if !known {
		return cty.DynamicVal, nil
	}
	return outputValues(outputs), nil
}

// outputValues returns the outputs of a configuration as an object.
func outputValues(outputs map[string]RemoteOutput) cty.Value {
	values := map[string]cty.Value{}
	for name, output := range outputs {
		values[name] = output.Value
		if output.Sensitive {
			values[name] = output.Value.Mark(sensitive)
		}
	}
	return cty.ObjectVal(values)
}
