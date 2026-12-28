// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
)

// target is a resource of the configuration, ready to be compared. Its
// object is nil when a value is not known.
type target struct {
	declared   *config.Resource
	kind       resource.Type
	connection string
	object     *resource.Object
}

// Check checks the resources of a configuration: their types, their
// arguments, and that two of them do not manage the same thing.
func Check(configuration *config.Config) hcl.Diagnostics {
	_, diags := targets(configuration)
	return diags
}

func targets(configuration *config.Config) ([]target, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	var list []target
	claims := map[string]*config.Resource{}
	for _, address := range configuration.Order {
		declared := configuration.Resources[address]
		object, _, objectDiags := resource.Decode(declared)
		diags = append(diags, objectDiags...)
		if objectDiags.HasErrors() {
			continue
		}
		kind, _ := resource.Lookup(declared.Type)
		t := target{declared: declared, kind: kind, object: object}
		if value := configuration.Hosts[declared.HostName].Value.GetAttr("connection"); value.IsKnown() && value.Type() == cty.String {
			t.connection = value.AsString()
		}
		list = append(list, t)
		if object == nil || t.connection == "" {
			continue
		}
		key := object.Attributes[kind.Key()]
		machine := t.connection
		if machine != config.ConnectionLocal {
			machine = "host " + declared.HostName
		}
		id := claim(machine, declared.Type, key)
		if other, ok := claims[id]; ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Managed twice",
				Detail:   fmt.Sprintf("%s already manages %s on the same machine, at %s.", other.Address(), key, other.Range),
				Subject:  declared.Range.Ptr(),
			})
			continue
		}
		claims[id] = declared
	}
	return list, diags
}

// claim identifies an object among all the machines.
func claim(machine, kind, key string) string {
	return machine + "\x00" + kind + "\x00" + key
}
