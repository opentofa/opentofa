// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
)

// The arguments of tofa in the block that configures a provider.
const (
	runOnArgument      = "run_on"
	privilegedArgument = "privileged"
)

// RunOn tells that a provider runs on a machine instead of this computer.
type RunOn struct {
	Range hcl.Range
	// Host is the machine, nil as long as its name is not known.
	Host *Host
	// Privileged tells to run it as root. It may be unknown.
	Privileged cty.Value
}

// placement is where a provider runs, as it is declared.
type placement struct {
	host       link
	privileged hcl.Expression
	rng        hcl.Range
}

// runsOnMachine tells whether the block of a provider names a machine.
func (s settings) runsOnMachine() bool {
	content, _, _ := s.body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: runOnArgument}}})
	return content != nil && content.Attributes[runOnArgument] != nil
}

// runsOnMachine tells whether a provider is declared to run on a machine.
func (c *Config) runsOnMachine(name string) bool {
	given, ok := c.settings[name]
	return ok && given.runsOnMachine()
}

// placementOf takes out of the block of a provider what tells where it runs. It is
// nil for this computer. An argument that the provider itself has stays its own.
func (r *resolver) placementOf(given settings, schema *provider.Schema) (*placement, hcl.Body, hcl.Diagnostics) {
	if schema.Attributes[runOnArgument] != nil || !given.runsOnMachine() {
		return nil, given.body, nil
	}
	sought := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: runOnArgument}}}
	if schema.Attributes[privilegedArgument] == nil {
		sought.Attributes = append(sought.Attributes, hcl.AttributeSchema{Name: privilegedArgument})
	}
	content, rest, diags := given.body.PartialContent(sought)
	expr := content.Attributes[runOnArgument].Expr
	host, ok := linkOf(expr)
	if !ok || !r.isHost(host) {
		return nil, rest, append(diags, invalidHost(expr))
	}
	place := &placement{host: host, rng: given.rng}
	if attribute, ok := content.Attributes[privilegedArgument]; ok {
		place.privileged = attribute.Expr
	}
	return place, rest, diags
}

// expressions returns those whose value is needed.
func (p *placement) expressions() []hcl.Expression {
	if p == nil || p.privileged == nil {
		return nil
	}
	return []hcl.Expression{p.privileged}
}

func (p *placement) links() []link {
	if p == nil {
		return nil
	}
	return []link{p.host}
}

// place returns where a provider runs, once the hosts are known, and the resources
// that it comes after.
func (r *resolver) place(known scope, declared *placement) (*RunOn, []string, hcl.Diagnostics) {
	if declared == nil {
		return nil, nil, nil
	}
	on := &RunOn{Range: declared.rng, Privileged: cty.False}
	name, diags := r.hostOf(known, declared.host)
	on.Host = r.Hosts[name]
	if expr := declared.privileged; expr != nil {
		value, valueDiags := known.of(expr)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.Bool, expr)
		}
		if !valueDiags.HasErrors() {
			value, valueDiags = shown(value, expr)
		}
		diags = append(diags, valueDiags...)
		if !value.IsNull() {
			on.Privileged = value
		}
	}
	block, _ := target(declared.host.block)
	return on, union(r.inherited[block], r.dependencies(known, declared.expressions())), diags
}
