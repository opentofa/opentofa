// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"reflect"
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
		values, notKnown, valueDiags := decodeArguments("An action", &declared.Resource, kind.Arguments())
		diags = append(diags, valueDiags...)
		host, hostKnown := reach(configuration.Hosts[declared.HostName])
		t := target{
			declared:  &declared.Resource,
			action:    declared,
			host:      host,
			reachable: hostKnown,
			object:    &resource.Object{Attributes: values},
			known:     len(notKnown) == 0 && hostKnown && declared.Privileged.IsKnown() && declared.Rollback.IsKnown() && declared.OnDelete.IsKnown() && !declared.Undetermined,
		}
		diags = append(diags, checkRollback(t)...)
		diags = append(diags, checkHealth(t)...)
		list = append(list, t)

	}
	return list, append(diags, refuseAfterHealth(configuration)...)
}

// addActions adds the actions to the end of the plan. Those that nothing
// triggers yet are there too: a change made during the apply may do it.
func (p *Plan) addActions(actions []target) error {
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
			onDelete:  t.declared.OnDelete.IsKnown() && t.declared.OnDelete.True(),
		}
		recorded := p.state.Actions[change.Address]
		if change.onDelete && recorded != nil {
			change.afterRemovals = recorded.Triggers
		}
		if !t.known {
			change.Desired, change.deferred = nil, &deferred{target: t, host: unreached(p.configuration, t)}
		}
		// A machine that was not finished is not known to be well.
		change.pending = change.pending || change.checksHealth() && p.state.UnfinishedHosts[change.Host]
		p.findCauses(change)
		if change.pending || len(change.causes)+len(change.removals) > 0 {
			change.Action = Run
		} else if t.known && !change.isKept(recorded) {
			change.Action = Refresh
		}
		change.unprotected = change.rollback > 0 && !p.undoable(change)
		p.Changes = append(p.Changes, change)
	}
	return nil
}

// dropActions drops what the state has of actions that are no longer declared.
func (p *Plan) dropActions(actions []target) {
	// What an action that is no longer declared had to do is dropped.
	declared := func(address string) bool {
		return p.engine.leavesState(address) || slices.ContainsFunc(actions, func(t target) bool { return t.action.Address() == address })
	}
	maps.DeleteFunc(p.state.Pending, func(address string, _ bool) bool { return !declared(address) && p.state.Actions[address] == nil })
	maps.DeleteFunc(p.state.Undo, func(address string, _ []state.Undo) bool { return !declared(address) })
}

// awaitActions keeps the actions that are set aside: a change that triggers one is made,
// and the state tells that the action is still to be done.
func (p *Plan) awaitActions(actions []target) {
	for _, t := range actions {
		if t.declared.Undetermined {
			continue
		}
		change := &Change{Address: t.address(), Host: t.declared.HostName, operation: t.action, rollback: rollbackOf(t)}
		if recorded := p.state.Actions[change.Address]; recorded != nil {
			change.afterRemovals = recorded.Triggers
		}
		p.waiting = append(p.waiting, change)
	}
}

// findCauses finds the changes of the plan that trigger an action.
func (p *Plan) findCauses(action *Change) {
	for _, change := range p.Changes {
		switch {
		case !action.causedBy(change):
		case change.Action == Delete:
			action.removals = append(action.removals, change.Address)
		default:
			action.causes = append(action.causes, change.Address)
		}
	}
	slices.Sort(action.causes)
}

// causedBy tells whether a change triggers an action.
func (c *Change) causedBy(change *Change) bool {
	if c.checksHealth() {
		return change.asksForHealth() && c.sharesMachine(change)
	}
	if change.operation == nil && change.Action == Delete {
		return slices.Contains(c.afterRemovals, change.Address)
	}
	return change.triggers() && slices.Contains(c.operation.Triggers, change.Address)
}

// kept returns what the state keeps of an action, nil when nothing is to be done
// after a removal.
func (c *Change) kept() *state.Action {
	if !c.onDelete || c.Desired == nil {
		return nil
	}
	kept := &state.Action{Resource: *c.at.recorded(c.Host), Triggers: c.operation.Triggers}
	kept.Attributes, kept.DependsOn = c.Desired.Attributes, c.operation.Dependencies
	return kept
}

// isKept tells whether the state already has what it keeps of an action. The keys that the
// machine may have are saved without being a change.
func (c *Change) isKept(recorded *state.Action) bool {
	kept := c.kept()
	if kept != nil && recorded != nil {
		kept.HostKey = recorded.HostKey
	}
	return reflect.DeepEqual(kept, recorded)
}

// keep puts in the state what it keeps of an action. It tells whether that
// changes something.
func (p *Plan) keep(action *Change) bool {
	kept, recorded := action.kept(), p.state.Actions[action.Address]
	if reflect.DeepEqual(kept, recorded) {
		return false
	}
	if kept == nil {
		delete(p.state.Actions, action.Address)
		return true
	}
	if p.state.Actions == nil {
		p.state.Actions = map[string]*state.Action{}
	}
	p.state.Actions[action.Address] = kept
	return true
}

// keepAction saves what the state keeps of an action that is not to be done now.
func (p *Plan) keepAction(change *Change, done func(*Change)) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if change.Action == None {
		if recorded := p.state.Actions[change.Address]; change.deferred == nil && recorded != nil && change.isKept(recorded) && p.keep(change) {
			return p.store.Write(p.state)
		}
		return nil
	}
	if change.gone {
		delete(p.state.Pending, change.Address)
	}
	p.keep(change)
	if err := p.store.Write(p.state); err != nil {
		return err
	}
	done(change)
	return nil
}

// addGoneActions adds the actions that are no longer declared and that the state
// has for the removal of their triggers. Each one comes just after it: what it
// needs may be removed next.
func (p *Plan) addGoneActions(actions []target) error {
	for _, address := range slices.Sorted(maps.Keys(p.state.Actions)) {
		if slices.ContainsFunc(actions, func(t target) bool { return t.action.Address() == address }) {
			continue
		}
		recorded := p.state.Actions[address]
		if p.engine.leaves(address) {
			if p.configuration.Actions[address] == nil {
				p.waiting = append(p.waiting, &Change{Address: address, Host: recorded.Host, operation: &config.Action{Triggers: recorded.Triggers}, afterRemovals: recorded.Triggers, gone: true})
			}
			continue
		}
		change := &Change{
			Address:       address,
			Host:          recorded.Host,
			Action:        Forget,
			Desired:       &resource.Object{Attributes: recorded.Attributes},
			dependsOn:     recorded.DependsOn,
			operation:     &config.Action{Triggers: recorded.Triggers},
			pending:       p.state.Pending[address],
			afterRemovals: recorded.Triggers,
			gone:          true,
		}
		p.findCauses(change)
		// The last apply may have failed after the removal of a trigger.
		removed := slices.ContainsFunc(recorded.Triggers, func(trigger string) bool {
			return p.state.Resources[trigger] == nil && p.state.Objects[trigger] == nil
		})
		if len(change.removals) == 0 && (!change.pending || !removed) {
			p.Changes = append(p.Changes, change)
			continue
		}
		change.Action = Run
		var err error
		if change.at, err = p.lastPlace(p.configuration, &recorded.Resource); err != nil {
			return err
		}
		next := slices.IndexFunc(p.Changes, func(other *Change) bool { return p.configuration.Resources[other.Address] == nil })
		if next < 0 {
			next = len(p.Changes)
		}
		for i, other := range p.Changes {
			if slices.Contains(change.removals, other.Address) {
				next = i + 1
			}
		}
		p.Changes = slices.Insert(p.Changes, next, change)
	}
	return nil
}

// advanceActions puts each action that something depends on before it. What the
// action itself waits for is already there: the configuration has this order.
func (p *Plan) advanceActions() {
	for i, action := range p.Changes {
		if action.operation == nil || action.gone || len(action.removals) > 0 {
			// The removals come last.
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
		plan := &Plan{state: recorded, store: store, machines: newMachines(connect).limit(engineOf(configuration)), configuration: configuration, engine: engineOf(configuration), alone: true}
		plan.machines.trust.learn(configuration, recorded)
		if err := plan.addActions(actions[i : i+1]); err != nil {
			_ = plan.machines.close()
			return nil, append(diags, failure("Unreachable host", err, actions[i].declared.Range.Ptr()))
		}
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
	if change.triggers() {
		added = p.taintAside(change.Address)
	}
	for _, other := range slices.Concat(p.Changes, p.waiting) {
		if other == change || other.operation == nil || !other.causedBy(change) {
			continue
		}
		added = p.keepUndo(change, other) || added
		if !other.gone && other.deferred == nil && !p.engine.leaves(other.Address) {
			// It may never be done, and its trigger be removed.
			added = p.keep(other) || added
		}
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
	release, err := p.hold(change)
	if err != nil {
		return err
	}
	defer release()
	if change.checksHealth() {
		err = p.waitForHealth(change)
	} else {
		err = p.machines.protect(change.at, change.rollback, p.undoOfAction(change), func() error {
			_, err := change.at.do(agent.Request{Operation: agent.Run, Object: change.Desired})
			return err
		})
	}
	if err != nil {
		return err
	}
	err = p.record(func() (bool, error) {
		kept := p.keep(change) || p.state.Pending[change.Address] || p.state.Undo[change.Address] != nil
		delete(p.state.Pending, change.Address)
		delete(p.state.Undo, change.Address)
		// The health of the machine is to be checked again.
		return p.setPending(change) || kept, nil
	})
	if err != nil {
		return err
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	done(change)
	return nil
}
