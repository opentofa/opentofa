// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/provider"
)

// dataRoot is the type of the blocks of the data sources, and the start of the
// references to them: data.TYPE.NAME.
const dataRoot = "data"

// decodeData decodes a data source: what a provider reads and does not manage.
func (c *Config) decodeData(block *hcl.Block) hcl.Diagnostics {
	source := c.providerOf(block.Labels[0])
	if source == nil {
		return hcl.Diagnostics{{
			Severity: hcl.DiagError, Summary: "Unknown data source", Detail: fmt.Sprintf("%q belongs to none of the providers of this directory. Only they have data sources.", block.Labels[0]), Subject: &block.LabelRanges[0],
		}}
	}
	data, diags := decodeExternal(block, source)
	data.Data = true
	if previous, ok := c.Data[data.Address()]; ok {
		return append(diags, duplicate(data.Address(), data.Range, previous.Range))
	}
	c.Data[data.Address()] = data
	return diags
}

// schemaOf returns the schema of a resource or of a data source.
func schemaOf(running *provider.Provider, block *Resource) (*provider.Schema, hcl.Diagnostics) {
	what, schemas := "resource type", running.Resources
	if block.Data {
		what, schemas = "data source", running.Data
	}
	schema, ok := schemas[block.Type]
	if ok {
		return schema, nil
	}
	return nil, hcl.Diagnostics{{
		Severity: hcl.DiagError, Summary: "Unknown " + what,
		Detail:  fmt.Sprintf("The provider %q has no %s %q. It has: %s.", block.Provider.Name, what, block.Type, strings.Join(slices.Sorted(maps.Keys(schemas)), ", ")),
		Subject: block.Range.Ptr(),
	}}
}

// onMachines returns the resources of machines, and the actions, that references name,
// directly or through local values, hosts and the variables of a module. Those that
// another data source waits for do not count: what it does not know yet tells it.
func (r *resolver) onMachines(references []hcl.Traversal) []string {
	var found []string
	for _, reference := range references {
		block, _ := target(reference)
		if all, ok := r.instances[block]; ok {
			found = union(found, r.notExternal(r.resources(all)))
			continue
		}
		found = union(found, r.behind[block])
		if root := reference.RootName(); root == "local" || root == "host" {
			for _, expr := range r.nodes[block].expressions {
				found = union(found, r.onMachines(expr.Variables()))
			}
		}
	}
	return found
}

func (r *resolver) notExternal(addresses []string) []string {
	addresses, _ = split(addresses)
	return slices.DeleteFunc(addresses, func(address string) bool { return r.external[address] })
}
