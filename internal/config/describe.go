// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"path/filepath"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// Description is what the files of a directory declare, before anything has a
// value, for other programs. A literal may be a secret, which only a provider can
// tell: the arguments only have what they refer to.
type Description struct {
	// Text is the first comment of main.hcl, without its license.
	Text      string                         `json:"description,omitempty"`
	Variables map[string]variableDescription `json:"variables,omitempty"`
	Locals    map[string]argumentDescription `json:"locals,omitempty"`
	Outputs   map[string]outputDescription   `json:"outputs,omitempty"`
	Hosts     map[string]blockDescription    `json:"hosts,omitempty"`
	Tunnels   map[string]blockDescription    `json:"tunnels,omitempty"`
	Remote    []string                       `json:"remote_states,omitempty"`
	Providers map[string]sourceDescription   `json:"providers,omitempty"`
	// Resources, Data and Actions are by address in the directory.
	Resources map[string]blockDescription  `json:"resources,omitempty"`
	Data      map[string]blockDescription  `json:"data,omitempty"`
	Actions   map[string]blockDescription  `json:"actions,omitempty"`
	Modules   map[string]sourceDescription `json:"modules,omitempty"`
}

type variableDescription struct {
	Description string `json:"description,omitempty"`
	// Type is written in HCL.
	Type     string `json:"type"`
	Required bool   `json:"required"`
	// Default is absent when the variable is required or sensitive.
	Default     json.RawMessage         `json:"default,omitempty"`
	Sensitive   bool                    `json:"sensitive"`
	Validations []validationDescription `json:"validations,omitempty"`
}

type validationDescription struct {
	Message   string `json:"message,omitempty"`
	Condition string `json:"condition,omitempty"`
}

type outputDescription struct {
	Description string   `json:"description,omitempty"`
	Sensitive   bool     `json:"sensitive"`
	References  []string `json:"references"`
}

// argumentDescription tells what an argument, or the nested blocks of a name,
// refer to: the addresses of declarations, sorted.
type argumentDescription struct {
	References []string `json:"references"`
}

type blockDescription struct {
	Type string `json:"type,omitempty"`
	// Provider is the one of the type, empty for a type that tofa has.
	Provider  string                         `json:"provider,omitempty"`
	Arguments map[string]argumentDescription `json:"arguments"`
}

// sourceDescription describes a provider, or the call of a module.
type sourceDescription struct {
	Source    string                         `json:"source"`
	Version   string                         `json:"version,omitempty"`
	Arguments map[string]argumentDescription `json:"arguments"`
	// Module is what the files of the module declare, nil when they are not read.
	Module *Description `json:"module,omitempty"`
}

// Describe returns what the files of a directory declare. It resolves no
// reference, starts no provider and does not read the modules that they call. The
// files give the source of the diagnostics.
func Describe(dir string) (*Description, map[string]*hcl.File, hcl.Diagnostics) {
	config, diags := read(newReader(), dir)
	if diags.HasErrors() {
		return nil, config.Files, diags
	}
	return config.describe(nil), config.Files, diags
}

// Describe returns what the files that gave the configuration declare, with those
// of its modules.
func (c *Config) Describe() (*Description, error) {
	// Once evaluated, the configuration has instances instead of blocks.
	blocks, diags := read(c.parser, c.dir)
	if diags.HasErrors() {
		return nil, diags
	}
	return blocks.describe([]string{absolute(c.dir)}), nil
}

// describe describes blocks that were read. The callers are the directories being
// described, to stop at a module that calls itself; without any, the modules are
// not read.
func (c *Config) describe(callers []string) *Description {
	d := &Description{
		Variables: map[string]variableDescription{}, Locals: map[string]argumentDescription{}, Outputs: map[string]outputDescription{},
		Hosts: map[string]blockDescription{}, Tunnels: map[string]blockDescription{}, Providers: map[string]sourceDescription{},
		Resources: map[string]blockDescription{}, Data: map[string]blockDescription{}, Actions: map[string]blockDescription{}, Modules: map[string]sourceDescription{},
	}
	for name, source := range c.Providers {
		d.Providers[name] = sourceDescription{Source: source.written, Version: source.Constraint.String(), Arguments: map[string]argumentDescription{}}
	}
	// They were read without an error.
	paths, _ := c.parser.list(c.dir)
	for _, path := range paths {
		file := c.Files[path]
		if filepath.Base(path) == "main"+Extension {
			d.Text = header(file.Bytes, path)
		}
		for _, block := range blocksOf(file) {
			c.describeBlock(d, block, file.Bytes, callers)
		}
	}
	slices.Sort(d.Remote)
	return d
}

func (c *Config) describeBlock(d *Description, block *hclsyntax.Block, source []byte, callers []string) {
	arguments := argumentsOf(block.Body)
	name := ""
	if len(block.Labels) > 0 {
		name = block.Labels[len(block.Labels)-1]
	}
	switch block.Type {
	case "variable":
		d.Variables[name] = variableOf(c.Variables[name], describeVariable(c.Variables[name], block, source))
	case "locals":
		for name, argument := range arguments {
			d.Locals[name] = argument
		}
	case "output":
		output := c.Outputs[name]
		d.Outputs[name] = outputDescription{Description: output.Description, Sensitive: output.Sensitive, References: arguments["value"].References}
	case "host":
		d.Hosts[name] = blockDescription{Arguments: arguments}
	case tunnelRoot:
		d.Tunnels[name] = blockDescription{Arguments: arguments}
	case "remote_state":
		d.Remote = append(d.Remote, name)
	case "provider":
		described := d.Providers[name]
		described.Arguments = arguments
		d.Providers[name] = described
	case "resource", dataRoot, actionRoot:
		// The lifecycle names arguments, not declarations.
		delete(arguments, lifecycleHeader.Type)
		described := blockDescription{Type: block.Labels[0], Arguments: arguments}
		address, to := block.Labels[0]+"."+name, d.Resources
		if block.Type != "resource" {
			address, to = block.Type+"."+address, map[string]map[string]blockDescription{dataRoot: d.Data, actionRoot: d.Actions}[block.Type]
		}
		if provider := c.providerOf(block.Labels[0]); provider != nil && block.Type != actionRoot {
			described.Provider = provider.Name
		}
		to[address] = described
	case "module":
		module := c.Modules[name]
		delete(arguments, "source")
		if module.remote != nil {
			delete(arguments, "version")
		}
		d.Modules[name] = sourceDescription{Source: module.Source, Version: module.Version, Arguments: arguments, Module: c.describeModule(module, callers)}
	}
}

func (c *Config) describeModule(module *Module, callers []string) *Description {
	if callers == nil {
		return nil
	}
	// A module without any instance may have errors that nothing reported.
	dir, diags := c.parser.enter(c.dir, module)
	if diags.HasErrors() || slices.Contains(callers, absolute(dir)) {
		return nil
	}
	inner, diags := read(c.parser, dir)
	if diags.HasErrors() {
		return nil
	}
	return inner.describe(append(slices.Clone(callers), absolute(dir)))
}

func variableOf(variable *Variable, docs VariableDocs) variableDescription {
	described := variableDescription{Description: docs.Description, Type: docs.Type, Required: docs.Required, Sensitive: docs.Sensitive}
	if variable.Default != cty.NilVal && !variable.Sensitive {
		// It is a constant, which JSON can always write.
		described.Default, _ = ctyjson.Marshal(variable.Default, variable.Default.Type())
	}
	for _, check := range docs.Checks {
		described.Validations = append(described.Validations, validationDescription(check))
	}
	return described
}

// argumentsOf returns what the arguments and the nested blocks of a body refer to,
// by name.
func argumentsOf(body *hclsyntax.Body) map[string]argumentDescription {
	arguments := map[string]argumentDescription{}
	add := func(name string, references []string) {
		arguments[name] = argumentDescription{References: append([]string{}, union(arguments[name].References, references)...)}
	}
	for name, attribute := range body.Attributes {
		add(name, referencesOf(attribute.Expr.Variables()))
	}
	for _, block := range body.Blocks {
		name := block.Type
		if name == "dynamic" && len(block.Labels) == 1 {
			name = block.Labels[0]
		}
		add(name, insideOf(block))
	}
	return arguments
}

// insideOf returns what a nested block refers to, without the iterator of a dynamic
// one.
func insideOf(block *hclsyntax.Block) []string {
	var found []string
	for _, attribute := range block.Body.Attributes {
		if block.Type != "dynamic" || attribute.Name != "iterator" {
			found = append(found, referencesOf(attribute.Expr.Variables())...)
		}
	}
	for _, inner := range block.Body.Blocks {
		found = append(found, insideOf(inner)...)
	}
	if block.Type == "dynamic" && len(block.Labels) == 1 {
		iterator := block.Labels[0]
		if attribute, ok := block.Body.Attributes["iterator"]; ok {
			iterator = hcl.ExprAsKeyword(attribute.Expr)
		}
		found = slices.DeleteFunc(found, func(address string) bool {
			return address == iterator+".key" || address == iterator+".value"
		})
	}
	return found
}

// referencesOf returns the addresses of the declarations that references name.
func referencesOf(references []hcl.Traversal) []string {
	var found []string
	for _, reference := range references {
		if address, ok := target(reference); ok && reference.RootName() != "each" && reference.RootName() != "count" {
			found = append(found, address)
		}
	}
	return found
}
