// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// allKnown returns what the state has of an object, and of the one that it needs.
func (p place) allKnown() map[string]string {
	if len(p.needed) == 0 {
		return p.known
	}
	all := maps.Clone(p.needed)
	maps.Copy(all, p.known)
	return all
}

// neededBy returns what the state has of the object that another one needs on the same
// machine, nil without any.
func (p *Plan) neededBy(configuration *config.Config, host transport.Host, kind resource.Type, attributes map[string]string) map[string]string {
	dependent, ok := kind.(resource.Dependent)
	if !ok {
		return nil
	}
	typeName, argument := dependent.Needs()
	other, _ := resource.Lookup(typeName)
	for _, address := range slices.Sorted(maps.Keys(p.state.Resources)) {
		recorded := p.state.Resources[address]
		if recorded.Type != typeName || recorded.Attributes[other.Key()] != attributes[argument] || lastHost(configuration, recorded).Endpoint() != host.Endpoint() {
			continue
		}
		needed := map[string]string{}
		for name, value := range recorded.Attributes {
			needed[resource.NeededName(typeName, name)] = value
		}
		return needed
	}
	return nil
}

// checkNeeds checks that what a resource needs is declared on the same host, and made
// before it.
func checkNeeds(list []target) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, t := range list {
		dependent, ok := t.kind.(resource.Dependent)
		if !ok || t.object == nil {
			continue
		}
		typeName, argument := dependent.Needs()
		if slices.ContainsFunc(list, func(other target) bool {
			return other.declared.Type == typeName && other.declared.HostName == t.declared.HostName &&
				(other.object == nil || other.key == t.object.Attributes[argument]) &&
				slices.Contains(t.declared.Dependencies, other.declared.Address())
		}) {
			continue
		}
		subject := t.declared.Range
		if attribute, ok := t.declared.Attributes[argument]; ok {
			subject = attribute.Expr.Range()
		}
		kind, _ := resource.Lookup(typeName)
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Missing " + typeName,
			Detail:   fmt.Sprintf("A %[1]s is only made on a %[2]s that a resource of the same host prepares. Refer to it: %[3]s = %[2]s.NAME.%[4]s.", t.declared.Type, typeName, argument, kind.Key()),
			Subject:  &subject,
		})
	}
	return diags
}
