// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"slices"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

// readAfterMachines returns the configuration once the data sources that come after
// resources of machines are read, if these do not change. The others wait for the
// apply. What a source gives may tell what the next ones come after: the
// configuration is evaluated again as long as there is something to compare.
func readAfterMachines(configuration *config.Config, store *state.Store, reached *machines) (*config.Config, hcl.Diagnostics) {
	engine := engineOf(configuration)
	if engine == nil {
		return configuration, nil
	}
	for {
		asked := engine.undecidedNow()
		if len(asked) == 0 {
			return configuration, nil
		}
		recorded, err := savedState(configuration, store)
		if err != nil {
			return configuration, hcl.Diagnostics{failure("Cannot read the state", err, nil)}
		}
		declared, diags := targets(configuration)
		actions, actionDiags := actionTargets(configuration)
		if diags = append(diags, actionDiags...); diags.HasErrors() {
			return configuration, diags
		}
		p := &Plan{state: recorded, store: store, machines: reached, configuration: configuration, rules: configuration.BlockRules(), engine: engine}
		p.files = managedFiles(configuration, declared, recorded)
		decided, diags := p.decide(asked, declared, actions)
		if diags.HasErrors() {
			return configuration, diags
		}
		engine.decide(decided)
		if configuration, diags = configuration.Again(); diags.HasErrors() {
			return configuration, diags
		}
	}
}

// decide tells which resources of machines, or actions, change something. Those that
// wait for a value are only there when nothing else can be told: they change.
func (p *Plan) decide(asked []string, declared, actions []target) (map[string]bool, hcl.Diagnostics) {
	byAddress := map[string]target{}
	for _, t := range slices.Concat(declared, actions) {
		byAddress[t.address()] = t
	}
	// What replaces a resource is compared too.
	all := slices.Clone(asked)
	var compared []target
	for i := 0; i < len(all); i++ {
		t, ok := byAddress[all[i]]
		if !ok || p.engine.leaves(all[i]) {
			continue
		}
		if t.action == nil && t.known {
			compared = append(compared, t)
		}
		for _, one := range triggersOf(t.declared) {
			if one.Provider == nil && !slices.Contains(all, one.Address()) {
				all = append(all, one.Address())
			}
		}
	}
	systems := slices.DeleteFunc(systemsAmong(declared), func(t target) bool { return p.engine.leaves(t.address()) })
	diags := p.reachAll(p.configuration, slices.Concat(compared, systems))
	if diags.HasErrors() {
		return nil, diags
	}
	claimed := claims(declared)
	if _, diags = p.awaitSystems(p.configuration, systems, claimed); diags.HasErrors() {
		return nil, diags
	}
	changing, errs := make([]bool, len(compared)), make([]error, len(compared))
	each(len(compared), func(i int) {
		change, err := p.compare(p.configuration, compared[i], claimed)
		if errs[i] = err; err == nil {
			tainted := change.Recorded != nil && change.Recorded.Tainted
			changing[i] = change.triggers() || change.unanswered != nil || tainted || p.engine.replaces(change.Address)
		}
	})
	changes := map[string]bool{}
	for i, t := range compared {
		if errs[i] != nil {
			diags = append(diags, failure("Cannot read "+t.address(), errs[i], t.declared.Range.Ptr()))
		}
		changes[t.address()] = changing[i]
	}
	decided := map[string]bool{}
	for _, address := range asked {
		t, ok := byAddress[address]
		if p.engine.leaves(address) {
			decided[address] = false
			continue
		}
		if ok && !t.known {
			continue
		}
		decided[address] = ok && (t.action != nil && p.runs(t) || p.replacedAfter(t, byAddress, changes, map[string]bool{}))
	}
	if len(decided) == 0 {
		for _, address := range asked {
			decided[address] = true
		}
	}
	return decided, diags
}

// replacedAfter tells whether a resource changes, or one whose change replaces it.
func (p *Plan) replacedAfter(t target, byAddress map[string]target, changes, seen map[string]bool) bool {
	address := t.address()
	if changes[address] || !t.known {
		return true
	}
	if seen[address] {
		return false
	}
	seen[address] = true
	return slices.ContainsFunc(triggersOf(t.declared), func(one *config.Resource) bool {
		if one.Provider != nil {
			o := p.engine.lookup(one.Address())
			return o != nil && o.action != None && o.action != Refresh
		}
		trigger, ok := byAddress[one.Address()]
		return ok && p.replacedAfter(trigger, byAddress, changes, seen)
	})
}

func triggersOf(declared *config.Resource) []*config.Resource {
	var list []*config.Resource
	for _, trigger := range declared.ReplaceTriggers {
		list = append(list, trigger.Resources...)
	}
	return list
}

// runs tells whether an action is done without the change of a declared resource: it
// was not done before, or what triggers it is removed. A data source also comes after
// its other triggers.
func (p *Plan) runs(t target) bool {
	address := t.address()
	recorded := p.state.Actions[address]
	return p.state.Pending[address] || recorded != nil && slices.ContainsFunc(recorded.Triggers, func(trigger string) bool {
		return p.configuration.Resources[trigger] == nil
	})
}

// undecidedAmong returns the addresses that were not compared yet. The caller holds the
// values.
func (e *Engine) undecidedAmong(addresses []string) []string {
	if e.recall {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(addresses), func(address string) bool {
		_, decided := e.onMachines[address]
		return decided
	})
}

// Awaits tells whether something that a host comes after is still to be made: its machine is
// not reached before. What is only removed does not wait.
func (e *Engine) Awaits(host *config.Host) bool {
	if e.saved == nil || e.recall {
		return false
	}
	e.values.Lock()
	defer e.values.Unlock()
	undecided := e.undecidedAmong(host.OnMachines)
	e.hosts[host.Name] = undecided
	e.waits[host.Name] = len(undecided) > 0 || e.changing(host.After) || e.changingOnMachines(host.OnMachines)
	return e.waits[host.Name]
}

// undecided returns the resources of machines that the data sources, and the hosts, wait for,
// to be compared. The caller holds the values.
func (e *Engine) undecided() []string {
	var list []string
	for _, source := range e.data {
		// One that is no longer declared stays as it was: what is decided counts.
		list = append(list, e.undecidedAmong(source.undecided)...)
	}
	for _, undecided := range e.hosts {
		list = append(list, e.undecidedAmong(undecided)...)
	}
	slices.Sort(list)
	return slices.Compact(list)
}

func (e *Engine) undecidedNow() []string {
	e.values.Lock()
	defer e.values.Unlock()
	return e.undecided()
}

func (e *Engine) decide(changing map[string]bool) {
	e.values.Lock()
	defer e.values.Unlock()
	for address, one := range changing {
		e.onMachines[address] = one
	}
}

// changingOnMachines tells whether one of the resources of machines is still to be
// changed. The caller holds the values.
func (e *Engine) changingOnMachines(addresses []string) bool {
	return slices.ContainsFunc(addresses, func(address string) bool { return e.onMachines[address] })
}

// changed tells that a resource of a machine, or an action, has nothing left to do: what
// waits for it can be read.
func (e *Engine) changed(address string) {
	e.values.Lock()
	defer e.values.Unlock()
	if e.onMachines[address] {
		e.onMachines[address] = false
		e.generation++
	}
}
