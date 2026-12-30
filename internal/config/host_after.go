// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// startTimeoutName is the argument of a host with the seconds that its machine may take to
// answer once what it comes after is made.
const startTimeoutName = "start_timeout"

// defaultStartTimeout is the one of a host that comes after something. A server can take
// several minutes before it starts a system.
const defaultStartTimeout = 900

// maxStartTimeout is the longest one, in seconds.
const maxStartTimeout = 7200

// comesAfter tells what a host comes after, and whether it still waits for it.
func (r *resolver) comesAfter(known scope, host *Host, after []link) hcl.Diagnostics {
	var diags hcl.Diagnostics
	var all []string
	for _, l := range after {
		addresses, linkDiags := r.linked(known, l)
		diags = append(diags, linkDiags...)
		all = union(all, addresses)
	}
	host.OnMachines = r.notExternal(all)
	for _, address := range all {
		if r.external[address] {
			host.After = append(host.After, address)
		}
	}
	host.Waits = len(all) > 0 && r.engine != nil && r.engine.Awaits(host)
	return diags
}

// StartTimeout is how long the machine may take to answer when it is reached during the
// apply. It is 0 when it is to answer at once.
func (h *Host) StartTimeout() time.Duration {
	value := cty.NullVal(cty.Number)
	if h.Value.Type().HasAttribute(startTimeoutName) {
		value = h.Value.GetAttr(startTimeoutName)
	}
	switch {
	case value.IsKnown() && !value.IsNull():
		seconds, _ := value.AsBigFloat().Int64()
		return time.Duration(seconds) * time.Second
	case len(h.After)+len(h.OnMachines) > 0:
		return defaultStartTimeout * time.Second
	}
	return 0
}

// checkStartTimeout returns what is wrong with a known number of seconds.
func checkStartTimeout(value cty.Value) string {
	if value.IsNull() {
		return ""
	}
	seconds := value.AsBigFloat()
	if number, _ := seconds.Int64(); !seconds.IsInt() || number < 0 || number > maxStartTimeout {
		return "The start_timeout of a host is a whole number of seconds, from 0 to 7200."
	}
	return ""
}
