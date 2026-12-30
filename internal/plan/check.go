// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// target is a resource of the configuration, ready to be compared.
type target struct {
	declared *config.Resource
	// action is set for an action, which has no kind.
	action *config.Action
	kind   resource.Type
	host   transport.Host
	object *resource.Object
	// key identifies the object on its machine, empty when it is not known.
	key string
	// values are the arguments that are set, and unknown the names of those whose
	// value is not known.
	values  map[string]string
	unknown []string
	// kept is what stays as it is on the machine, nil for nothing.
	kept *resource.Kept
	// matches is what is ignored in the texts, nil for nothing.
	matches *resource.Matches
	// reachable tells that how to reach the host is known.
	reachable bool
	// known tells that every value is known.
	known bool
	// sensitive tells that the content must not be shown.
	sensitive bool
}

// Check checks the resources of a configuration: their types, their
// arguments, and that two of them do not manage the same thing.
func Check(configuration *config.Config) hcl.Diagnostics {
	if diags := configuration.Failed(); diags.HasErrors() {
		return diags
	}
	_, diags := targets(configuration)
	_, actionDiags := actionTargets(configuration)
	diags = append(diags, configuration.BlockRules().StillDeclared()...)
	return append(diags, actionDiags...)
}

func targets(configuration *config.Config) ([]target, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	var list []target
	claims := map[string]*config.Resource{}
	for _, address := range configuration.Order {
		declared := configuration.Resources[address]
		if declared.Provider != nil {
			// The provider checked it when it got its value.
			continue
		}
		t, objectDiags := decodeTarget(declared)
		diags = append(diags, objectDiags...)
		if objectDiags.HasErrors() {
			continue
		}
		host, hostKnown := reach(configuration.Hosts[declared.HostName])
		t.host, t.reachable = host, hostKnown
		t.known = hostKnown && t.object != nil && declared.Privileged.IsKnown() && declared.Rollback.IsKnown() && declared.CreateOnly.IsKnown() && !declared.Undetermined
		t.sensitive = config.IsSensitive(declared.Value)
		diags = append(diags, checkRollback(t)...)
		diags = append(diags, checkCreateOnly(t)...)
		diags = append(diags, checkTriggers(configuration, t)...)
		diags = append(diags, checkCreateFirst(t)...)
		list = append(list, t)
		if t.object == nil || declared.Undetermined {
			continue
		}
		machine := "host " + declared.HostName
		if hostKnown {
			machine = host.Endpoint()
		}
		id := claim(machine, declared.Type, t.key)
		if other, ok := claims[id]; ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Managed twice",
				Detail:   fmt.Sprintf("%s already manages %s on the same machine, at %s.", other.Address(), t.key, other.Range),
				Subject:  declared.Range.Ptr(),
			})
			continue
		}
		claims[id] = declared
	}
	if !diags.HasErrors() {
		diags = append(diags, checkNeeds(list)...)
		diags = append(diags, checkSystems(configuration, list)...)
	}
	return list, diags
}

func (t target) address() string {
	if t.action != nil {
		return t.action.Address()
	}
	return t.declared.Address()
}

// claims returns the objects that the resources manage, as far as they are known.
func claims(declared []target) map[string]bool {
	claimed := map[string]bool{}
	for _, t := range declared {
		if t.reachable && t.key != "" {
			claimed[claim(t.host.Endpoint(), t.declared.Type, t.key)] = true
		}
	}
	return claimed
}

// claim identifies an object among all the machines.
func claim(machine, kind, key string) string {
	return machine + "\x00" + kind + "\x00" + key
}
