// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// CheckTarget tells what is wrong with the address of something to choose.
func CheckTarget(text string) error {
	_, err := state.ParseAddress(text)
	return err
}

// ofHosts tells whether the choice is about hosts, and hasTargets whether it is about
// addresses.
func (c *Choice) ofHosts() bool    { return c != nil && len(c.Hosts)+len(c.Labels) > 0 }
func (c *Choice) hasTargets() bool { return c != nil && len(c.Targets)+len(c.Excludes) > 0 }

// advice tells how to have something that the addresses leave out.
func (c *Choice) advice(address string) string {
	if len(c.Excludes) > 0 {
		return ". Leave neither it nor what it depends on out: " + address
	}
	return ". Choose it too, with -target=" + address
}

// aims is what the targets of a choice give. They are found in a configuration that was
// evaluated without any of the objects of the providers, then again as long as the values of
// what is chosen change them.
type aims struct {
	// found tells that they were found once, and passes how many times they changed.
	found  bool
	passes int
	// left holds what they leave, without what the hosts leave, and data the data sources
	// among it. providers are those of what is chosen: the others are not configured.
	left, data, providers map[string]bool
}

// maxPasses is the number of times that what is chosen may change what is chosen.
const maxPasses = 20

// leavesTarget tells whether the value of something is not to be looked for: it is left out by
// the targets, or these are not known yet. The caller may hold the values.
func (e *Engine) leavesTarget(address string) bool {
	if !e.choice.hasTargets() || e.recall {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	return !e.aside.aims.found || e.aside.aims.left[address]
}

// unusedByTargets tells whether nothing that is chosen needs a provider, as far as it is known.
func (e *Engine) unusedByTargets(name string) bool {
	if !e.choice.hasTargets() || e.recall {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	return !e.aside.aims.providers[name]
}

// aimed finds what the targets choose.
type aimed struct {
	engine        *Engine
	configuration *config.Config
	recorded      *state.State
	what          scope
	data          map[string]*config.Resource
	sources       map[string]*config.Source
	// away is what the hosts leave out.
	away map[string]string
	// owners holds the addresses of the state that an object of a machine has.
	owners map[string][]string
	// objects holds the objects of the machines that are declared, by address.
	objects map[string]string
	chosen  map[string]bool
	// providers are those that it needs.
	providers map[string]bool
}

// separateTargets adds to what the hosts leave out what the targets do. It returns the names of
// the hosts that have something chosen.
func (e *Engine) separateTargets(configuration *config.Config, recorded *state.State, what scope, left map[string]string) (map[string]bool, *aims, hcl.Diagnostics) {
	e.aside.mutex.Lock()
	data := maps.Clone(e.aside.data)
	e.aside.mutex.Unlock()
	e.values.Lock()
	sources := maps.Clone(e.sources)
	e.values.Unlock()
	a := &aimed{engine: e, configuration: configuration, recorded: recorded, what: what, data: data, sources: sources, away: maps.Clone(left), chosen: map[string]bool{}, providers: map[string]bool{}}
	if what.declared {
		a.owners, a.objects = ownersOf(configuration, recorded), map[string]string{}
		declared, _ := targets(configuration)
		for _, t := range declared {
			if t.reachable && t.key != "" {
				a.objects[t.address()] = claim(t.host.Endpoint(), t.declared.Type, t.key)
			}
		}
	}
	all := a.all()
	var none []string
	excluded := map[string]bool{}
	for _, text := range slices.Concat(e.choice.Targets, e.choice.Excludes) {
		target, err := state.ParseAddress(text)
		if err != nil {
			return nil, nil, hcl.Diagnostics{failure("Nothing to choose", err, nil)}
		}
		found, isExcluded := false, len(e.choice.Excludes) > 0
		for _, address := range slices.Sorted(maps.Keys(all)) {
			switch {
			case !aimsAt(target, address):
				continue
			case isExcluded:
				excluded[address], found = true, true
			default:
				found = found || a.data[address] == nil
				a.add(address)
			}
		}
		switch {
		case !found && isExcluded:
			none = append(none, "-exclude="+text)
		case !found:
			none = append(none, "-target="+text)
		}
	}
	if len(e.choice.Excludes) > 0 {
		a.exclude(excluded, all)
	}
	a.join()
	now := &aims{found: true, left: map[string]bool{}, data: map[string]bool{}, providers: a.providers}
	hosts := map[string]bool{}
	some := false
	for address, host := range all {
		_, isAway := left[address]
		switch {
		case a.chosen[address]:
			if a.data[address] == nil {
				some, hosts[host] = true, true
			}
		case a.data[address] != nil:
			now.left[address], now.data[address] = true, true
		case !isAway:
			now.left[address], left[address] = true, host
		}
	}
	var diags hcl.Diagnostics
	switch where := "in the configuration nor in the state"; {
	case len(none) > 0:
		if !what.declared {
			where = "in the state"
		}
		diags = append(diags, failure("Nothing to choose", fmt.Errorf("nothing %s fits %s", where, strings.Join(none, ", ")), nil))
	case !some && len(e.choice.Excludes) == 0:
		diags = append(diags, failure("Nothing to choose", fmt.Errorf("nothing fits %s together", e.choice), nil))
	}
	return hosts, now, diags
}

// all returns the hosts, by address, of what can be chosen: what is declared, unless the plan
// is not about it, and what the state has.
func (a *aimed) all() map[string]string {
	all := map[string]string{}
	for address, one := range a.recorded.Resources {
		all[address] = one.Host
	}
	for address := range a.recorded.Objects {
		all[address] = ""
	}
	for address, one := range a.recorded.Actions {
		all[address] = one.Host
	}
	if a.what.declared {
		for address, one := range a.configuration.Resources {
			all[address] = one.HostName
		}
		for address, one := range a.configuration.Actions {
			all[address] = one.HostName
		}
		for address := range a.data {
			all[address] = ""
		}
	}
	return all
}

// aimsAt tells whether an address is the one that is given, one of its instances or something
// that a module has. An instance whose key is not known may be any one.
func aimsAt(target state.Address, address string) bool {
	if base := formerOf(address); base != "" {
		address = base
	}
	return target.Names(withKeys(address, target.String()))
}

// withKeys gives the keys of an address to another one where it has unknown ones, as long as
// both are the same before.
func withKeys(pattern, address string) string {
	parts := strings.Split(pattern, unknownKey)
	filled := parts[0]
	for _, part := range parts[1:] {
		key := unknownKey
		if rest, ok := strings.CutPrefix(address, filled); ok && keyLength(rest) > 0 {
			key = rest[:keyLength(rest)]
		}
		filled += key + part
	}
	return filled
}

// add chooses something, with all that it depends on.
func (a *aimed) add(address string) {
	if _, away := a.away[address]; away || a.chosen[address] {
		return
	}
	var needed []string
	if !a.what.declared {
		if a.chosen[address] = true; !a.what.removing {
			needed = managed(a.recorded)[address]
		}
	} else if one := a.declared(address); one != nil {
		a.chosen[address] = true
		needed = slices.Concat(one.Dependencies, one.Needs, a.use(one.Provider))
		// The object that it takes is not to be removed under its former address.
		for _, owner := range a.owners[a.objects[address]] {
			if a.declared(owner) == nil {
				needed = append(needed, owner)
			}
		}
	} else if a.exists(address) {
		a.chosen[address] = true
		if object := a.recorded.Objects[address]; object != nil {
			needed = a.use(a.sources[object.Provider])
		}
		for pattern := range a.configuration.Resources {
			if strings.Contains(pattern, unknownKey) && isInstance(pattern, address) {
				// It may still be declared: this is told as in a plan of everything.
				needed = append(needed, pattern)
			}
		}
	}
	for _, one := range needed {
		a.add(one)
	}
}

// exclude chooses all but some addresses and what depends on them.
func (a *aimed) exclude(excluded map[string]bool, all map[string]string) {
	addresses := slices.Sorted(maps.Keys(all))
	existing := managed(a.recorded)
	isExcluded := func(address string) bool { return excluded[address] }
	for before := -1; before != len(excluded); {
		before = len(excluded)
		for _, address := range addresses {
			if excluded[address] {
				// What something left out still needs is not removed.
				for _, needed := range existing[address] {
					if a.isGone(needed) {
						excluded[needed] = true
					}
				}
				continue
			}
			if slices.ContainsFunc(a.needs(address), isExcluded) || slices.ContainsFunc(a.triggersOf(address), isExcluded) {
				excluded[address] = true
			}
		}
	}
	for address := range excluded {
		if _, away := a.away[address]; !away {
			a.away[address] = all[address]
		}
	}
	for _, address := range addresses {
		a.add(address)
	}
}

// needs returns what must be left out for something to be left out with it.
func (a *aimed) needs(address string) []string {
	one := a.declared(address)
	if !a.what.declared || one == nil {
		if a.what.removing || a.what.declared {
			// It is removed before what it needs.
			return nil
		}
		return managed(a.recorded)[address]
	}
	needed := slices.Concat(one.Dependencies, one.Needs)
	if one.Provider != nil {
		needed = append(needed, one.Provider.Needs...)
	}
	if action := a.configuration.Actions[address]; action != nil {
		// What is left out triggers nothing now.
		needed = slices.DeleteFunc(needed, func(needed string) bool { return slices.Contains(action.Triggers, needed) })
	}
	for _, owner := range a.owners[a.objects[address]] {
		if a.declared(owner) == nil {
			needed = append(needed, owner)
		}
	}
	return needed
}

// triggersOf returns the removals that an action waits for: it is only done once, after the
// last one.
func (a *aimed) triggersOf(address string) []string {
	one := a.recorded.Actions[address]
	if one == nil || !a.isGone(address) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(one.Triggers), func(trigger string) bool { return !a.isGone(trigger) })
}

// use returns what a provider needs.
func (a *aimed) use(source *config.Source) []string {
	if source == nil {
		return nil
	}
	a.providers[source.Name] = true
	return source.Needs
}

// declared returns what is declared at an address, nil without anything.
func (a *aimed) declared(address string) *config.Resource {
	if one := a.configuration.Resources[address]; one != nil {
		return one
	}
	if one := a.configuration.Actions[address]; one != nil {
		return &one.Resource
	}
	return a.data[address]
}

func (a *aimed) exists(address string) bool {
	return a.recorded.Resources[address] != nil || a.recorded.Objects[address] != nil || a.recorded.Actions[address] != nil
}

// join chooses what goes with what is chosen: the actions that it triggers, and the health
// checks of its machines. What they need is not chosen for them, except what is only read.
func (a *aimed) join() {
	if !a.what.declared && !a.what.removing {
		return
	}
	a.joinActions()
	if !a.what.declared {
		return
	}
	names, machines := map[string]bool{}, map[string]bool{}
	for address := range a.chosen {
		if one := a.declared(address); one != nil {
			names[one.HostName] = true
			if host, known := reach(a.configuration.Hosts[one.HostName]); known {
				machines[host.Endpoint()] = true
			}
		} else if one := a.recorded.Resources[address]; one != nil {
			names[one.Host] = true
			machines[lastHost(a.configuration, one).Endpoint()] = true
		}
	}
	delete(names, "")
	for address, one := range a.configuration.Actions {
		if one.Type != resource.HealthCheckType {
			continue
		}
		host, known := reach(a.configuration.Hosts[one.HostName])
		if names[one.HostName] || known && machines[host.Endpoint()] {
			a.addWithData(address)
		}
	}
}

func (a *aimed) joinActions() {
	if a.what.declared {
		for address, one := range a.configuration.Actions {
			joins := slices.ContainsFunc(one.Triggers, func(trigger string) bool { return a.chosen[trigger] })
			if recorded := a.recorded.Actions[address]; recorded != nil {
				joins = joins || slices.ContainsFunc(recorded.Triggers, a.removes)
			}
			if joins && one.Type != resource.HealthCheckType {
				a.addWithData(address)
			}
		}
	}
	for address, one := range a.recorded.Actions {
		if a.what.declared && a.configuration.Actions[address] != nil || !slices.ContainsFunc(one.Triggers, a.removes) {
			continue
		}
		// It is only done once: after the last one.
		if !slices.ContainsFunc(one.Triggers, a.leavesRemoval) {
			a.addWithData(address)
		}
	}
}

// removes tells whether something is chosen and is to be removed, and leavesRemoval whether it
// is to be removed and is not chosen.
func (a *aimed) removes(address string) bool { return a.chosen[address] && a.isGone(address) }

func (a *aimed) leavesRemoval(address string) bool { return !a.chosen[address] && a.isGone(address) }

func (a *aimed) isGone(address string) bool {
	return a.exists(address) && (!a.what.declared || a.declared(address) == nil)
}

// addWithData chooses something with the data sources that it reads.
func (a *aimed) addWithData(address string) {
	if _, away := a.away[address]; away || a.chosen[address] {
		return
	}
	a.chosen[address] = true
	if one := a.declared(address); a.what.declared && one != nil {
		for _, needed := range slices.Concat(one.Dependencies, one.Needs, a.use(one.Provider)) {
			if a.data[needed] != nil {
				a.addWithData(needed)
			}
		}
	}
}

// settle keeps what the targets give, and asks for another evaluation when it is not what they
// gave before. The caller holds the mutex.
func (a *asides) settle(now *aims) (settled bool, err error) {
	if a.aims.found && maps.Equal(a.aims.left, now.left) && maps.Equal(a.aims.data, now.data) && maps.Equal(a.aims.providers, now.providers) {
		return true, nil
	}
	now.passes = a.aims.passes + 1
	if a.aims = *now; now.passes > maxPasses {
		return false, fmt.Errorf("what is chosen changes with the values of what is chosen: choose more of it, or plan without an address")
	}
	a.found++
	return false, nil
}

// refuseSystems refuses to change a machine that does not run its system yet when this system is
// left out: it would be done on the one that installs it, and lost.
func (p *Plan) refuseSystems(declared, actions []target, claimed map[string]bool) hcl.Diagnostics {
	if p.engine == nil || !p.engine.choice.hasTargets() {
		return nil
	}
	p.engine.aside.mutex.Lock()
	aims := p.engine.aside.aims
	p.engine.aside.mutex.Unlock()
	var systems []target
	needed, ranges := map[string]string{}, map[string]*hcl.Range{}
	for _, system := range systemsAmong(declared) {
		if !aims.left[system.address()] {
			continue
		}
		if user := p.userOf(system, slices.Concat(declared, actions), aims); user != "" {
			systems, needed[system.address()], ranges[system.address()] = append(systems, system), user, system.declared.Range.Ptr()
		}
	}
	if len(systems) == 0 {
		return nil
	}
	diags := p.reachAll(p.configuration, systems)
	if diags.HasErrors() {
		return diags
	}
	changes, diags := p.awaitSystems(p.configuration, systems, claimed)
	for _, address := range slices.Sorted(maps.Keys(changes)) {
		if change := changes[address]; change.restarts {
			if change.at.machine != nil {
				change.at.machine.awaits.Store(nil)
			}
			diags = append(diags, failure("Left out and needed", fmt.Errorf("%s waits for %s, which is left out by %s and does not run yet%s", needed[address], address, p.engine.choice, p.engine.choice.advice(address)), ranges[address]))
		}
	}
	return diags
}

// userOf returns what is chosen and uses the machine of a system, empty without anything. What
// the system itself needs comes before it.
func (p *Plan) userOf(system target, all []target, aims aims) string {
	before := comesBefore(p.configuration, system.address())
	for _, t := range all {
		if !p.engine.leaves(t.address()) && !before[t.address()] && t.machine() == system.machine() {
			return t.address()
		}
	}
	for _, address := range slices.Sorted(maps.Keys(p.state.Resources)) {
		if p.configuration.Resources[address] == nil && !p.engine.leaves(address) && system.reachable && lastHost(p.configuration, p.state.Resources[address]).Endpoint() == system.host.Endpoint() {
			return address
		}
	}
	p.engine.values.Lock()
	defer p.engine.values.Unlock()
	for _, name := range slices.Sorted(maps.Keys(p.engine.sources)) {
		source := p.engine.sources[name]
		if !aims.providers[name] {
			continue
		}
		on := slices.ContainsFunc(p.engine.waysOf(source), func(one way) bool { return system.reachable && one.host.Endpoint() == system.host.Endpoint() })
		if on || slices.Contains(p.engine.unreachedBy(source), system.declared.HostName) {
			return fmt.Sprintf("the provider %q", name)
		}
	}
	return ""
}

// Rest tells that the targets left something, which nobody looked at, and is empty when they
// did not.
func (p *Plan) Rest() string {
	if !p.options.Choice.hasTargets() || len(p.LeftOut()) == 0 {
		return ""
	}
	option := "-target"
	if len(p.options.Choice.Excludes) > 0 {
		option = "-exclude"
	}
	return "The rest was not looked at, and may have changes to make: plan again without " + option + ".\n"
}

// partly tells whether something of a host is left out by the targets, or all of it.
func (p *Plan) partly(host string) bool {
	p.engine.aside.mutex.Lock()
	defer p.engine.aside.mutex.Unlock()
	for address, one := range p.engine.aside.left {
		if one == host && p.engine.aside.aims.left[address] {
			return true
		}
	}
	return !slices.ContainsFunc(p.Changes, func(change *Change) bool { return change.Host == host })
}
