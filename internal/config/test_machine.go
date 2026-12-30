// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// Machine is a disposable machine, reached over SSH, that somebody names for a test:
// it takes the place of a host. No file can name one.
type Machine struct {
	Address string
	// User is empty, and Port is 0, for those of ssh.
	User string
	Port int
}

// Applied tells whether the test can be applied on machines.
func (t *Test) Applied() bool { return t.applied }

// Load evaluates the configuration of a test for machines, given by name of host. A
// host without one is an error: the addresses in the files are not used.
func (t *Test) Load(engine Engine, machines map[string]Machine) (*Config, hcl.Diagnostics) {
	if machines == nil {
		machines = map[string]Machine{}
	}
	tested, diags := t.evaluate(engine, machines)
	if diags.HasErrors() {
		return tested, tested.withoutSecrets(append(tested.Failed(), diags...))
	}
	for _, address := range slices.Sorted(maps.Keys(tested.Resources)) {
		// What a provider makes elsewhere is on no disposable machine.
		if one := tested.Resources[address]; one.Provider != nil && !tested.runsOnMachine(one.Provider.Name) {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Not on a machine of the test",
				Detail:   fmt.Sprintf("%s belongs to the provider %q, which does not run on a machine of the test: applying it could change something real. Give this provider a run_on, or do not apply this test.", address, one.Provider.Name),
				Subject:  one.Range.Ptr(),
			})
		}
	}
	return tested, tested.withoutSecrets(diags)
}

// moveTo replaces all that tells how to reach a host with a machine. Its labels stay.
func (h *Host) moveTo(machines map[string]Machine) hcl.Diagnostics {
	to, ok := machines[h.Name]
	if !ok {
		return hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Host without a machine",
			Detail:   fmt.Sprintf("This test is applied, and nothing tells on which disposable machine %s is: give it with -machine '%s=ADDRESS'.", h.Address(), h.Name),
			Subject:  h.Range.Ptr(),
		}}
	}
	values := map[string]cty.Value{"connection": cty.StringVal(ConnectionSSH), "address": cty.StringVal(to.Address)}
	if to.User != "" {
		values["user"] = cty.StringVal(to.User)
	}
	if to.Port != 0 {
		values["port"] = cty.NumberIntVal(int64(to.Port))
	}
	labels := h.Attributes[labelsName]
	if h.Attributes = (hcl.Attributes{}); labels != nil {
		h.Attributes[labelsName] = labels
	}
	for name, value := range values {
		h.Attributes[name] = &hcl.Attribute{Name: name, Expr: hcl.StaticExpr(value, h.Range), Range: h.Range, NameRange: h.Range}
	}
	return nil
}

// hostsIn returns the names of the hosts that expressions refer to, and of those that
// these ones need.
func hostsIn(hosts map[string]*Host, list []hcl.Expression) map[string]bool {
	used := map[string]bool{}
	for len(list) > 0 {
		var next []hcl.Expression
		for _, expr := range list {
			for _, reference := range expr.Variables() {
				address, _ := target(reference)
				name, ok := strings.CutPrefix(address, "host.")
				if host := hosts[name]; ok && host != nil && !used[name] {
					used[name] = true
					next = append(next, append(host.repetition.expressions(), expressions(host.Attributes)...)...)
				}
			}
		}
		list = next
	}
	return used
}
