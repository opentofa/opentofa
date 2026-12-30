// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import "github.com/opentofa/opentofa/internal/state"

// Entries returns what the plan changes, for the history of the state. Before Apply, the
// results are not known. After it, over is true and each change has one.
func (p *Plan) Entries(over bool) []state.EntryChange {
	var list []state.EntryChange
	for _, change := range p.Changes {
		// The apply looks again at what the machine cannot tell yet.
		if change.Action == None && change.result == "" && (over || change.unanswered == nil) {
			continue
		}
		one := change.Entry()
		if over && one.Result == "" {
			one.Result = state.NotMade
		}
		list = append(list, one)
	}
	if !over {
		p.changing = nil
		for _, name := range p.changedOutputs() {
			action := Update
			if p.state.Outputs[name] == nil {
				action = Create
			} else if p.outputs[name] == nil && !p.later[name] {
				action = Delete
			}
			p.changing = append(p.changing, state.EntryChange{Address: "output." + name, Action: string(action)})
		}
		return append(list, p.changing...)
	}
	result := state.Done
	if len(p.changedOutputs()) > 0 {
		result = state.NotMade
	}
	for _, one := range p.changing {
		one.Result = result
		list = append(list, one)
	}
	return list
}

// Entry returns a change for the history of the state, without any value.
func (c *Change) Entry() state.EntryChange {
	host := c.Host
	if c.object != nil {
		// The one of its provider may only be known after the apply.
		if host = c.object.hostName(); host == laterValue {
			host = ""
		}
	}
	return state.EntryChange{
		Address: c.Address, Former: c.Former, Host: host, Action: string(c.Action), Result: c.result,
		Erases: c.Action != None && c.Actual.Loses() != "", Purged: c.purges(), Restarts: c.restarts,
	}
}
