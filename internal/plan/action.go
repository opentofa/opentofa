// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// actionTargets checks the actions of a configuration.
func actionTargets(configuration *config.Config) ([]target, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	var list []target
	for _, address := range slices.Sorted(maps.Keys(configuration.Actions)) {
		declared := configuration.Actions[address]
		kind, ok := resource.LookupAction(declared.Type)
		if !ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unknown action type",
				Detail:   fmt.Sprintf("There is no action type %q. The types are: %s.", declared.Type, strings.Join(resource.ActionTypes(), ", ")),
				Subject:  declared.Range.Ptr(),
			})
			continue
		}
		values, known, valueDiags := decodeArguments("An action", &declared.Resource, kind.Arguments())
		diags = append(diags, valueDiags...)
		host, hostKnown := reach(configuration.Hosts[declared.HostName])
		t := target{
			declared:  &declared.Resource,
			action:    declared,
			host:      host,
			reachable: hostKnown,
			object:    &resource.Object{Attributes: values},
			known:     known && hostKnown && declared.Privileged.IsKnown() && declared.Rollback.IsKnown() && !declared.Undetermined,
		}
		diags = append(diags, checkRollback(t)...)
		list = append(list, t)

	}
	return list, diags
}

// addActions adds the actions to the end of the plan. Those that nothing
// triggers yet are there too: a change made during the apply may do it.
func (p *Plan) addActions(actions []target) error {
	changed := map[string]bool{}
	for _, change := range p.Changes {
		changed[change.Address] = change.triggers()
	}
	for _, t := range actions {
		var at place
		if t.reachable {
			var err error
			if at, err = p.place(t.host, t.declared.Type, t.declared.Privileged.IsKnown() && t.declared.Privileged.True()); err != nil {
				return err
			}
		}
		change := &Change{
			Address:   t.action.Address(),
			Host:      t.declared.HostName,
			Action:    None,
			Desired:   t.object,
			at:        at,
			dependsOn: t.declared.Dependencies,
			rollback:  rollbackOf(t),
			operation: t.action,
			pending:   p.state.Pending[t.action.Address()],
		}
		if !t.known {
			change.Desired, change.deferred = nil, &deferred{target: t}
		}
		for _, trigger := range t.action.Triggers {
			if changed[trigger] {
				change.causes = append(change.causes, trigger)
			}
		}
		if change.pending || len(change.causes) > 0 {
			change.Action = Run
		}
		change.unprotected = change.rollback > 0 && !p.undoable(change)
		p.Changes = append(p.Changes, change)
	}
	// What an action that is no longer declared had to do is dropped.
	declared := func(address string) bool {
		return slices.ContainsFunc(actions, func(t target) bool { return t.action.Address() == address })
	}
	maps.DeleteFunc(p.state.Pending, func(address string, _ bool) bool { return !declared(address) })
	maps.DeleteFunc(p.state.Undo, func(address string, _ []state.Undo) bool { return !declared(address) })
	return nil
}

// advanceActions puts each action that something depends on before it. What the
// action itself waits for is already there: the configuration has this order.
func (p *Plan) advanceActions() {
	for i, action := range p.Changes {
		if action.operation == nil {
			continue
		}
		first := slices.IndexFunc(p.Changes[:i], func(change *Change) bool { return slices.Contains(change.dependsOn, action.Address) })
		if first >= 0 {
			p.Changes = slices.Insert(slices.Delete(p.Changes, i, i+1), first, action)
		}
	}
}

// RunAction returns the planner of one action, done whatever has changed.
func RunAction(address string) func(*config.Config, *state.Store, Connect) (*Plan, hcl.Diagnostics) {
	return func(configuration *config.Config, store *state.Store, connect Connect) (*Plan, hcl.Diagnostics) {
		actions, diags := actionTargets(configuration)
		if diags.HasErrors() {
			return nil, diags
		}
		i := slices.IndexFunc(actions, func(t target) bool { return t.action.Address() == address })
		if i < 0 {
			return nil, append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Unknown action",
				Detail:   fmt.Sprintf("%s is not declared. An action is named action.TYPE.NAME, after the name of its module if it has one.", address),
			})
		}
		if diags = append(diags, ready(configuration, actions[i])...); diags.HasErrors() {
			return nil, diags
		}
		recorded, err := savedState(configuration, store)
		if err != nil {
			return nil, append(diags, failure("Cannot read the state", err, nil))
		}
		plan := &Plan{state: recorded, store: store, machines: newMachines(connect), configuration: configuration, engine: engineOf(configuration)}
		pending, undo := maps.Clone(recorded.Pending), maps.Clone(recorded.Undo)
		if err := plan.addActions(actions[i : i+1]); err != nil {
			_ = plan.machines.close()
			return nil, append(diags, failure("Unreachable host", err, actions[i].declared.Range.Ptr()))
		}
		recorded.Pending, recorded.Undo = pending, undo
		plan.Changes[0].Action = Run
		return plan, diags
	}
}

// triggers tells whether a change is one that actions wait for.
func (c *Change) triggers() bool {
	return c.operation == nil && (c.Action == Create || c.Action == Update || c.Action == Replace)
}

// setPending records that the actions a change triggers are to be done, until
// they are: a failure in between does not lose them.
func (p *Plan) setPending(change *Change) (added bool) {
	if !change.triggers() {
		return false
	}
	for _, other := range p.Changes {
		if other.operation == nil || !slices.Contains(other.operation.Triggers, change.Address) {
			continue
		}
		added = p.keepUndo(change, other) || added
		if p.state.Pending[other.Address] {
			continue
		}
		if p.state.Pending == nil {
			p.state.Pending = map[string]bool{}
		}
		p.state.Pending[other.Address] = true
		added = true
	}
	return added
}

// operate does an action.
func (p *Plan) operate(change *Change, done func(*Change)) error {
	if change.deferred != nil {
		if err := p.settleAction(change); err != nil {
			return err
		}
	}
	err := p.machines.protect(change.at, change.rollback, p.undoOfAction(change), func() error {
		_, err := change.at.do(agent.Request{Operation: agent.Run, Object: change.Desired})
		return err
	})
	if err != nil {
		return err
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if p.state.Pending[change.Address] || p.state.Undo[change.Address] != nil {
		delete(p.state.Pending, change.Address)
		delete(p.state.Undo, change.Address)
		if err := p.store.Write(p.state); err != nil {
			return err
		}
	}
	done(change)
	return nil
}
