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

	modules "github.com/opentofa/opentofa/internal/module"
)

// Module is a call of a module: another directory of configuration, which gets
// values and gives its outputs.
type Module struct {
	Name string
	// Source is the path of the directory, from the one of the caller, or the
	// address of a remote module, whose Version is a constraint, if it has one.
	Source, Version string
	// Attributes are the values given to the variables of the module.
	Attributes hcl.Attributes
	// DependsOn is the list of the resources to handle before those of the
	// module, nil when it is not set.
	DependsOn hcl.Expression
	Range     hcl.Range

	source hcl.Range
	// remote is what the address of a remote module tells, nil for a directory.
	remote     *modules.Source
	repetition repetition
}

// Address is the name of the module in a reference.
func (m *Module) Address() string { return "module." + m.Name }

var moduleSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "source", Required: true}, {Name: "depends_on"}},
}

func (c *Config) decodeModule(block *hcl.Block) hcl.Diagnostics {
	repeated, remain, diags := block.Body.PartialContent(&hcl.BodySchema{Attributes: repetitionSchema})
	times, timesDiags := decodeRepetition(repeated)
	diags = append(diags, timesDiags...)
	content, remain, contentDiags := remain.PartialContent(moduleSchema)
	diags = append(diags, contentDiags...)
	attributes, attributeDiags := remain.JustAttributes()
	diags = append(diags, attributeDiags...)

	module := &Module{Name: block.Labels[0], Attributes: attributes, Range: block.DefRange, repetition: times}
	if attribute, ok := content.Attributes["depends_on"]; ok {
		module.DependsOn = attribute.Expr
	}
	if attribute, ok := content.Attributes["source"]; ok {
		module.source = attribute.Expr.Range()
		// It is read before anything has a value.
		value, valueDiags := attribute.Expr.Value(nil)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.String, attribute.Expr)
		}
		diags = append(diags, valueDiags...)
		if !valueDiags.HasErrors() {
			if !value.IsNull() {
				module.Source = value.AsString()
			}
			diags = append(diags, module.decodeSource()...)
		}
	}
	if previous, ok := c.Modules[module.Name]; ok {
		return append(diags, duplicate(module.Address(), module.Range, previous.Range))
	}
	c.Modules[module.Name] = module
	return diags
}

// decodeSource reads the source of a module, and its version when it is a remote
// one. A directory has none: its version is one of its variables, if any.
func (m *Module) decodeSource() hcl.Diagnostics {
	if modules.IsLocal(m.Source) {
		return nil
	}
	if attribute, ok := m.Attributes["version"]; ok {
		delete(m.Attributes, "version")
		value, diags := attribute.Expr.Value(nil)
		if diags.HasErrors() {
			return diags
		}
		if value.Type() != cty.String || value.IsNull() || value.AsString() == "" {
			return invalid(attribute.Expr, `The version of a remote module is a text, such as "1.2.3" or "~> 1.2".`)
		}
		m.Version = value.AsString()
	}
	var err error
	if m.remote, err = modules.ParseSource(m.Source, m.Version); err != nil {
		// The line of the source is not shown when it may hold a password.
		subject := m.source
		if strings.ContainsAny(m.Source, "@?") {
			subject = m.Range
		}
		return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid module", Detail: sentence(err), Subject: subject.Ptr()}}
	}
	return nil
}

// sentence returns the text of an error as a sentence.
func sentence(err error) string {
	text := ended(err)
	return strings.ToUpper(text[:1]) + text[1:]
}

// ended ends the text of an error with a dot, unless it ends with something to
// write.
func ended(err error) string {
	text := err.Error()
	if strings.Contains(text, "\n") {
		return text
	}
	return text + "."
}

// caller is what a module gets from the configuration that calls it.
type caller struct {
	// prefix is the start of the addresses of what the module declares.
	prefix string
	// directories are those of the callers, to find a module that calls itself.
	directories []string
	// hosts holds the names of the hosts given to the variables, empty when
	// they are not known yet.
	hosts map[string]string
	// inherited holds the resources that the values of the variables depend on,
	// by address of variable, and after those that everything comes after.
	inherited map[string][]string
	after     []string
	// behind holds those of machines that the variables name, for the data sources.
	behind map[string][]string
	// undetermined tells that the instances of the module are not known yet.
	undetermined bool
	// engine runs the providers, and sources holds those of all the modules by
	// name. external holds the addresses of the resources of the providers, also
	// of all the modules.
	engine   Engine
	sources  map[string]*Source
	external map[string]bool
	// conditions holds what the conditions of all the modules gave.
	conditions *Conditions
}

// addModule adds the node of the call of a module.
func (r *resolver) addModule(block *Module) hcl.Diagnostics {
	after, diags := linksOf(block.DependsOn, true)
	if diags.HasErrors() {
		return diags
	}
	address := block.Address()
	r.nodes[address] = node{
		declared:    block.Range,
		repetition:  block.repetition,
		expressions: expressions(block.Attributes),
		links:       after,
		after:       r.providerNodes(block),
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			return r.repeat(known, block.repetition, func(one instance, known scope) (cty.Value, hcl.Diagnostics) {
				var diags hcl.Diagnostics
				given := caller{
					prefix:       r.prefix + address + one.suffix + ".",
					directories:  append(slices.Clone(r.directories), absolute(r.dir)),
					hosts:        map[string]string{},
					inherited:    map[string][]string{},
					behind:       map[string][]string{},
					after:        r.after,
					undetermined: r.undetermined || one.suffix == unknownSuffix,
					engine:       r.engine,
					sources:      r.sources,
					external:     r.external,
					conditions:   r.conditions,
				}
				for _, l := range after {
					addresses, linkDiags := r.linked(known, l)
					diags = append(diags, linkDiags...)
					given.after = union(given.after, addresses)
				}
				if diags.HasErrors() {
					return cty.DynamicVal, diags
				}
				given.after = union(given.after, r.instancesNeed(known, block.repetition))
				return r.call(block, r.prefix+address+one.suffix, given, known)
			})
		},
	}
	return nil
}

func absolute(dir string) string {
	if path, err := filepath.Abs(dir); err == nil {
		dir = path
	}
	if path, err := filepath.EvalSymlinks(dir); err == nil {
		dir = path
	}
	return dir
}

// call reads a module, gives it its values, and adds what it declares to the
// configuration. It returns the outputs.
func (r *resolver) call(block *Module, address string, given caller, known scope) (cty.Value, hcl.Diagnostics) {
	dir, diags := r.parser.enter(r.dir, block)
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	if slices.Contains(given.directories, absolute(dir)) {
		return cty.DynamicVal, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Module cycle",
			Detail:   "This module calls itself, directly or through another one.",
			Subject:  block.source.Ptr(),
		}}
	}
	module, diags := read(r.parser, dir)
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil {
			diagnostic.Subject = block.source.Ptr()
		}
	}
	for _, name := range slices.Sorted(maps.Keys(module.Hosts)) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Host in a module",
			Detail:   "A module does not choose its hosts: it gets them through variables whose type is host.",
			Subject:  module.Hosts[name].Range.Ptr(),
		})
	}
	for _, name := range slices.Sorted(maps.Keys(module.RemoteStates)) {
		if remote := module.RemoteStates[name]; remote.Unit != "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unit read in a module",
				Detail:   "Only the configuration of a unit reads the outputs of another one: it gives them to the module through variables.",
				Subject:  remote.Range.Ptr(),
			})
		}
	}
	if module.state != nil {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "State in a module",
			Detail:   "The resources of a module are in the state of the configuration that calls it, which tells where it is.",
			Subject:  module.state,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(module.Tunnels)) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Tunnel in a module",
			Detail:   "A tunnel is for the configuration of a provider, which only the configuration that calls the module has.",
			Subject:  module.Tunnels[name].Range.Ptr(),
		})
	}
	for _, name := range slices.Sorted(maps.Keys(module.settings)) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Provider configured in a module",
			Detail:   "A module lists the providers it uses; only the configuration that calls it configures them.",
			Subject:  module.settings[name].rng.Ptr(),
		})
	}
	for _, name := range slices.Sorted(maps.Keys(module.trust)) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Trusted keys in a module",
			Detail:   "A module does not tell whom to trust: only the configuration that is applied, or its stack, has trust blocks.",
			Subject:  module.trust[name].declared.Ptr(),
		})
	}
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	if diags = append(diags, r.give(block, module, given, known)...); diags.HasErrors() {
		return cty.DynamicVal, diags
	}

	inner := newResolver(module, given)
	r.called[address] = inner
	if diags = append(diags, inner.run()...); diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	maps.Copy(r.Resources, module.Resources)
	maps.Copy(r.Actions, module.Actions)
	r.Order = append(r.Order, module.Order...)
	r.instances[block.Address()] = append(r.instances[block.Address()], address)
	// What uses an output comes after the whole module, and after what its
	// values come from.
	r.data = append(r.data, inner.data...)
	r.members[address] = union(module.Order, given.after, needed(inner.data))
	for _, addresses := range given.inherited {
		r.members[address] = union(r.members[address], addresses)
	}
	outputs := map[string]cty.Value{}
	for name := range module.Outputs {
		outputs[name] = inner.known.values[outputNode(name)]
	}
	return cty.ObjectVal(outputs), diags
}

// give gives their values to the variables of a module.
func (r *resolver) give(block *Module, module *Config, given caller, known scope) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(block.Attributes)) {
		attribute := block.Attributes[name]
		variable, ok := module.Variables[name]
		if !ok {
			detail := fmt.Sprintf("The module has no variable %q.", name)
			if len(module.Variables) > 0 {
				detail += " Its variables are: " + strings.Join(slices.Sorted(maps.Keys(module.Variables)), ", ") + "."
			}
			if name == "version" && block.remote == nil {
				detail += " A directory of this computer has no version to choose: only a remote module has one."
			}
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError, Summary: "Unsupported argument", Detail: detail, Subject: attribute.NameRange.Ptr(),
			})
			continue
		}
		given.inherited[variable.Address()] = r.dependencies(known, []hcl.Expression{attribute.Expr})
		given.behind[variable.Address()] = r.onMachines(attribute.Expr.Variables())
		if variable.host {
			l, ok := linkOf(attribute.Expr)
			if !ok || !r.isHost(l) {
				diags = append(diags, invalidHost(attribute.Expr))
				continue
			}
			hostName, hostDiags := r.hostOf(known, l)
			diags = append(diags, hostDiags...)
			given.hosts[name] = hostName
			given.inherited[variable.Address()] = r.neededByHost(l, hostName)
		}
		value, valueDiags := known.of(attribute.Expr)
		if !valueDiags.HasErrors() && value.IsNull() && variable.Default != cty.NilVal {
			continue
		}
		if !valueDiags.HasErrors() {
			value, valueDiags = variable.convert(value, attribute.Expr)
		}
		diags = append(diags, valueDiags...)
		variable.Input, variable.given = value, attribute.Expr.Range().Ptr()
	}
	for _, name := range slices.Sorted(maps.Keys(module.Variables)) {
		if _, ok := block.Attributes[name]; !ok && module.Variables[name].Default == cty.NilVal {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Missing argument",
				Detail:   fmt.Sprintf("The module needs a value for its variable %q.", name),
				Subject:  block.Range.Ptr(),
			})
		}
	}
	return diags
}

// isHost tells whether a link names a host, or a variable that holds one.
func (r *resolver) isHost(l link) bool {
	switch l.block.RootName() {
	case "host":
		return true
	case "var":
		address, _ := target(l.block)
		variable, ok := r.Variables[strings.TrimPrefix(address, "var.")]
		// One that is not declared has its own error.
		return l.key == nil && (!ok || variable.host)
	}
	return false
}

func invalidHost(expr hcl.Expression) *hcl.Diagnostic {
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Invalid host",
		Detail:   "This is a reference to a host, such as host.web1, or to a variable of a module whose type is host.",
		Subject:  expr.Range().Ptr(),
	}
}
