// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/logging"
)

// dataSource is what a provider read for a data source.
type dataSource struct {
	declared cty.Value
	// value is nil until it is read: something that it needs is not made yet.
	value *cty.Value
	// undecided holds the resources of machines that it comes after and that were
	// not compared yet: they may change.
	undecided []string
}

// Data returns the value of a data source. It is read once, as soon as what is
// declared is known and what it comes after is made; it is unknown until then.
func (e *Engine) Data(source *config.Resource) (cty.Value, hcl.Diagnostics) {
	running, err := e.Provider(source.Provider)
	if err != nil {
		return cty.DynamicVal, hcl.Diagnostics{failure("Cannot start a provider", err, source.Range.Ptr())}
	}
	schema := running.Data[source.Type]
	unknown := schema.Unknown(source.Declared)
	if e.saved == nil || source.Undetermined {
		return unknown, running.ValidateData(e.context, source.Type, source.Declared)
	}
	e.values.Lock()
	defer e.values.Unlock()
	address := source.Address()
	e.aside.read(address, source)
	if e.leaves(address) || e.leavesTarget(address) || e.without(source.Provider) {
		delete(e.data, address)
		return unknown, nil
	}
	declared, _ := source.Declared.UnmarkDeep()
	former := e.data[address]
	if former != nil && former.value != nil && former.declared.RawEquals(declared) {
		return *former.value, nil
	}
	read := &dataSource{declared: declared, undecided: e.undecidedAmong(source.OnMachines)}
	e.data[address] = read
	diags := running.ValidateData(e.context, source.Type, declared)
	_, configured := e.configured[source.Provider.Name]
	if diags.HasErrors() || !configured || source.Held || !declared.IsWhollyKnown() || len(read.undecided) > 0 || e.changing(source.After) || e.changingOnMachines(source.OnMachines) {
		return unknown, diags
	}
	logging.Debug("reading a data source", "address", address, "provider", source.Provider.Name)
	value := cty.DynamicVal
	acting, readDiags := e.acting(source.Provider)
	if !readDiags.HasErrors() {
		var found hcl.Diagnostics
		value, found = acting.ReadData(e.context, source.Type, declared)
		readDiags = append(readDiags, e.explain(source.Provider.Name, found)...)
	}
	if readDiags.HasErrors() && e.lostWay(source.Provider) {
		delete(e.data, address)
		return unknown, nil
	}
	if readDiags.HasErrors() && e.recall {
		// What is only removed, or an action, may not need it.
		for _, diagnostic := range readDiags {
			diagnostic.Severity = hcl.DiagWarning
			diagnostic.Detail = fmt.Sprintf("%s is not read. %s", address, diagnostic.Detail)
		}
		return unknown, append(diags, readDiags...)
	}
	if diags = append(diags, readDiags...); !diags.HasErrors() {
		read.value = &value
	}
	return value, diags
}

// changing tells whether one of the objects is still to be changed.
func (e *Engine) changing(addresses []string) bool {
	for _, address := range addresses {
		o := e.objects[address]
		if _, made := e.made[address]; !made && o != nil && o.action != None && o.action != Refresh {
			return true
		}
	}
	return false
}

// unread tells whether a data source waits for a change.
func (e *Engine) unread() bool {
	for _, source := range e.data {
		if source.value == nil {
			return true
		}
	}
	return false
}
