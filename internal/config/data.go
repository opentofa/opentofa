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

// checkAfter refuses a data source that waits for something on a machine: the
// plan cannot tell yet whether that changes.
func (r *resolver) checkAfter(data *Resource) hcl.Diagnostics {
	for _, address := range data.After {
		if !r.external[address] {
			return hcl.Diagnostics{{
				Severity: hcl.DiagError, Summary: "Invalid dependency",
				Detail:  fmt.Sprintf("%s is read while the plan is made, and cannot wait for %s, which is on a machine. It can only depend on the resources of a provider.", data.Address(), address),
				Subject: data.Range.Ptr(),
			}}
		}
	}
	return nil
}
