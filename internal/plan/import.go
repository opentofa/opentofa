// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

// Imported is an object that the state now has.
type Imported struct {
	// ID is the one that the provider gives to the object, empty when there is
	// none to show. It may not be the one that named it.
	ID string
	// Others holds the types of what the provider gave with the object, which is
	// not imported.
	Others []string
}

// Import puts an object that exists in the state, at the address of a declared
// resource, without changing it. The ID is what the provider names it by, and is
// in no message: it may be a secret. The engine of the configuration recalls the
// state, which must be locked.
func Import(configuration *config.Config, store *state.Store, address, id string) (*Imported, hcl.Diagnostics) {
	recorded, err := savedState(configuration, store)
	if err != nil {
		return nil, hcl.Diagnostics{failure("Cannot read the state", err, nil)}
	}
	if recorded.Objects[address] != nil || recorded.Resources[address] != nil {
		return nil, hcl.Diagnostics{failure("Already managed", fmt.Errorf("%s is already in the state. To import another object there, stop managing this one first, with tofa state rm", address), nil)}
	}
	declared, diags := importable(configuration, address)
	if diags.HasErrors() {
		return nil, diags
	}
	object, imported, diags := engineOf(configuration).find(declared, id)
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil {
			diagnostic.Subject = declared.Range.Ptr()
		}
	}
	if diags.HasErrors() {
		return nil, diags
	}
	recorded.Objects[address] = object
	if err := store.Write(recorded); err != nil {
		return nil, append(diags, failure("Cannot save the state", err, nil))
	}
	return imported, diags
}

// importable returns the declared resource that has an address, when a provider
// manages it.
func importable(configuration *config.Config, address string) (*config.Resource, hcl.Diagnostics) {
	declared := configuration.Resources[address]
	if declared == nil || declared.Undetermined {
		return nil, hcl.Diagnostics{notDeclared(configuration, address)}
	}
	if declared.Provider != nil {
		return declared, nil
	}
	if _, _, diags := decode(declared); diags.HasErrors() {
		return nil, diags
	}
	return nil, hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Nothing to import",
		Detail:   address + " is on a machine, not in a provider. It needs no import: tofa apply starts to manage what is already there, and tofa plan shows what it would change.",
		Subject:  declared.Range.Ptr(),
	}}
}

// notDeclared tells that no resource has an address, and which instances its block
// has.
func notDeclared(configuration *config.Config, address string) *hcl.Diagnostic {
	var instances []string
	for _, other := range configuration.Order {
		declared := configuration.Resources[other]
		if before, _, _ := strings.Cut(other, "[?]"); declared.Undetermined && strings.HasPrefix(address, before+"[") {
			return unknownValue(configuration, address, declared.Range)
		}
		name, _, _ := strings.Cut(declared.Name, "[")
		if block := declared.Module + declared.Type + "." + name; address == block || strings.HasPrefix(address, block+"[") {
			instances = append(instances, other)
		}
	}
	detail := address + " is not a resource of the configuration. Declare it first."
	if len(instances) > 0 {
		detail = fmt.Sprintf("%s is not a resource of the configuration. Its block declares: %s.", address, strings.Join(instances, ", "))
	}
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown resource", Detail: detail}
}

// find returns the object that an ID names, as the state keeps the one of a
// declared resource.
func (e *Engine) find(declared *config.Resource, id string) (*state.Object, *Imported, hcl.Diagnostics) {
	running, err := e.Provider(declared.Provider)
	if err != nil {
		return nil, nil, hcl.Diagnostics{failure("Cannot start a provider", err, nil)}
	}
	e.values.Lock()
	_, configured := e.configured[declared.Provider.Name]
	e.values.Unlock()
	if !configured {
		return nil, nil, hcl.Diagnostics{unknownSettings(declared.Provider.Name)}
	}
	named, others, diags := running.Import(e.context, declared.Type, id)
	if diags.HasErrors() {
		return nil, nil, e.tunnels.explain(declared.Provider.Name, diags)
	}
	found, readDiags := running.Read(e.context, declared.Type, named)
	if diags = append(diags, readDiags...); diags.HasErrors() {
		return nil, nil, e.tunnels.explain(declared.Provider.Name, diags)
	}
	if found.Value.IsNull() {
		return nil, nil, append(diags, failure("No such object", fmt.Errorf("the provider %q finds no %s with this ID", declared.Provider.Name, declared.Type), nil))
	}
	schema := running.Resources[declared.Type]
	o := &object{source: declared.Provider, typeName: declared.Type, found: found, sensitive: sensitiveNames(schema, declared.Declared)}
	recorded, err := o.record(found, schema, declared.Dependencies)
	if err != nil {
		return nil, nil, append(diags, failure("Cannot save the object", err, nil))
	}
	return recorded, &Imported{ID: o.id(), Others: others}, diags
}
