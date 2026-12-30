// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
)

// awaited is a system that a machine is to run, and does not run yet. Until then, nothing else
// is read nor changed there: it would be on the system that makes this one.
type awaited struct {
	address string
	// installs tells that the plan makes this system: it may bring what the plan cannot know.
	installs bool
}

// awaits returns the system that a place waits for, nil when there is none or when this place
// is what makes it.
func (p place) awaits() *awaited {
	if p.machine == nil || p.early {
		return nil
	}
	return p.machine.awaits.Load()
}

// machineOf identifies the machine of a target, as far as it is known.
func (t target) machine() string {
	if t.reachable {
		return t.host.Endpoint()
	}
	return unknownMachine(t.declared.HostName)
}

// unknownMachine stands for the machine of a host that is only reached during the apply.
func unknownMachine(host string) string { return "host " + host }

// systemsAmong returns the targets that are the systems of their machines.
func systemsAmong(list []target) []target {
	return slices.DeleteFunc(slices.Clone(list), func(t target) bool {
		_, ok := t.kind.(resource.Successor)
		return !ok
	})
}

// comesBefore returns all that a declaration depends on, directly or not.
func comesBefore(configuration *config.Config, address string) map[string]bool {
	seen := map[string]bool{}
	var visit func(string)
	visit = func(address string) {
		var list []string
		if declared := configuration.Resources[address]; declared != nil {
			list = declared.Dependencies
		} else if declared := configuration.Actions[address]; declared != nil {
			list = slices.Concat(declared.Dependencies, declared.Triggers)
		}
		for _, one := range list {
			if !seen[one] {
				seen[one] = true
				visit(one)
			}
		}
	}
	visit(address)
	return seen
}

// checkSystems checks that nothing but what a system needs comes before it on its machine: it
// would be made on the system that installs this one, and lost.
func checkSystems(configuration *config.Config, list []target) hcl.Diagnostics {
	systems := systemsAmong(list)
	if len(systems) == 0 {
		return nil
	}
	var diags hcl.Diagnostics
	refuse := func(t target, detail string) {
		diags = append(diags, &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid " + t.declared.Type, Detail: detail, Subject: t.declared.Range.Ptr()})
	}
	actions, _ := actionTargets(configuration)
	for _, t := range systems {
		if t.reachable && t.host.Local {
			refuse(t, "This computer cannot be the one that is installed: it would restart during the apply.")
			continue
		}
		needed, _ := t.kind.(resource.Successor).Needs()
		before := comesBefore(configuration, t.address())
		for _, other := range slices.Concat(list, actions) {
			if before[other.address()] && other.machine() == t.machine() && (other.action != nil || other.declared.Type != needed) {
				refuse(t, fmt.Sprintf("%s depends on %s, on the same machine: it would be made before the installation, and lost. Only a %s comes before.", t.address(), other.address(), needed))
			}
		}
	}
	return diags
}

// awaitSystems reads the declared systems, and finds the machines that do not run theirs yet. It
// returns the changes of these systems. The machines must be connected.
func (p *Plan) awaitSystems(configuration *config.Config, declared []target, claimed map[string]bool) (map[string]*Change, hcl.Diagnostics) {
	systems := systemsAmong(declared)
	if len(systems) == 0 {
		return nil, nil
	}
	p.early, p.awaited = map[string]bool{}, map[string]*awaited{}
	var diags hcl.Diagnostics
	for _, t := range systems {
		p.early[t.address()] = true
		for address := range comesBefore(configuration, t.address()) {
			p.early[address] = true
		}
	}
	changes, errs := make([]*Change, len(systems)), make([]error, len(systems))
	each(len(systems), func(i int) {
		if t := systems[i]; t.reachable && t.key != "" && t.declared.Privileged.IsKnown() && t.declared.CreateOnly.IsKnown() {
			changes[i], errs[i] = p.compare(configuration, t, claimed)
		} else {
			changes[i], errs[i] = p.postpone(configuration, t)
		}
	})
	list := map[string]*Change{}
	for i, t := range systems {
		if errs[i] != nil {
			diags = append(diags, failure("Cannot read "+t.address(), errs[i], t.declared.Range.Ptr()))
			continue
		}
		change, successor := changes[i], t.kind.(resource.Successor)
		list[t.address()] = change
		switch {
		case change.Actual != nil:
			change.restarts = !successor.Runs(change.Actual.Attributes)
		case change.Desired == nil && change.Recorded != nil:
			change.restarts = !successor.Runs(change.Recorded.Attributes)
		default:
			change.restarts = true
		}
		var waiting *awaited
		if change.restarts {
			waiting = &awaited{address: t.address(), installs: change.Actual == nil}
			p.awaited[t.machine()] = waiting
		}
		if change.at.machine != nil {
			change.at.machine.awaits.Store(waiting)
		}
	}
	return list, diags
}

// holdBack puts all that waits for a system after it. The providers that would already use the
// machine are refused.
func (p *Plan) holdBack() hcl.Diagnostics {
	if len(p.awaited) == 0 {
		return nil
	}
	through, diags := p.providersThatWait()
	for _, change := range p.Changes {
		if change.object != nil {
			change.after = through[change.object.source.Name]
		} else if waiting := change.at.awaits(); waiting != nil {
			change.after = waiting
		} else if change.at.machine == nil && !p.early[change.Address] {
			change.after = p.awaited[unknownMachine(change.Host)]
		}
	}
	if diags.HasErrors() {
		return diags
	}
	return p.sortBySystems()
}

// providersThatWait returns the systems that the providers wait for, by provider.
func (p *Plan) providersThatWait() (map[string]*awaited, hcl.Diagnostics) {
	waiting := map[string]*awaited{}
	if p.engine == nil {
		return waiting, nil
	}
	var diags hcl.Diagnostics
	p.engine.values.Lock()
	defer p.engine.values.Unlock()
	for name, source := range p.engine.sources {
		for _, host := range p.engine.unreachedBy(source) {
			if system := p.awaited[unknownMachine(host)]; system != nil {
				diags = append(diags, failure("System that does not run yet", fmt.Errorf("the provider %q needs host.%s, which is only reached during the apply, before %s is installed there. Apply the installation without this provider first, or put it in another unit of a stack", name, host, system.address), source.Range.Ptr()))
			}
		}
		for _, one := range p.engine.waysOf(source) {
			system := p.awaited[one.host.Endpoint()]
			if system == nil {
				continue
			}
			if waiting[name] = system; p.engine.used(source) {
				diags = append(diags, failure("System that does not run yet", fmt.Errorf("the provider %q %s, and the plan needs it before %s runs there. Apply the installation without this provider first, or put it in another unit of a stack", name, one.text, system.address), source.Range.Ptr()))
			}
		}
	}
	return waiting, diags
}

// unreachedBy returns the hosts that a provider runs on, or goes through, and that are only
// reached during the apply.
func (e *Engine) unreachedBy(source *config.Source) []string {
	var hosts []string
	if on := source.RunOn; on != nil && on.Host != nil {
		if _, known := reach(on.Host); !known {
			hosts = append(hosts, on.Host.Name)
		}
	}
	e.tunnels.mutex.Lock()
	defer e.tunnels.mutex.Unlock()
	for _, name := range source.Tunnels {
		if host, unreached := e.tunnels.unreached[name]; unreached {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// used tells whether a provider already reached a machine.
func (e *Engine) used(source *config.Source) bool {
	if sent := e.senders.of(source.Name); sent != nil {
		return sent.tried.Load()
	}
	for _, one := range e.tunnels.of(source.Name) {
		if one.Tried() {
			return true
		}
	}
	return false
}

// sortBySystems moves the changes that wait for a system after it, and keeps the order of the
// others.
func (p *Plan) sortBySystems() hcl.Diagnostics {
	n := len(p.Changes)
	next, left := make([][]int, n), make([]int, n)
	for i, change := range p.Changes {
		for j, other := range p.Changes {
			if i == j {
				continue
			}
			causes := change.operation != nil && slices.Contains(change.operation.Triggers, other.Address)
			if change.waitsFor(other) || j < i && (causes || change.follows(other)) && !other.waitsFor(change) {
				next[j] = append(next[j], i)
				left[i]++
			}
		}
	}
	sorted := make([]*Change, 0, n)
	for range n {
		i := slices.Index(left, 0)
		if i < 0 {
			return hcl.Diagnostics{failure("Cannot order the changes", fmt.Errorf("the system of a machine needs something that waits for this system"), nil)}
		}
		left[i] = -1
		sorted = append(sorted, p.Changes[i])
		for _, j := range next[i] {
			left[j]--
		}
	}
	p.Changes = sorted
	return nil
}

// waitsFor tells whether a change waits for the system that another one makes.
func (c *Change) waitsFor(other *Change) bool {
	return c.after != nil && c.after.address == other.Address
}

// welcome checks what is found on a system that was awaited, before a change that the plan
// announced without looking there.
func (c *Change) welcome(now *Change, key string) error {
	switch {
	case c.after == nil || now.Previous == nil:
	case now.before.host.Endpoint() == now.at.host.Endpoint():
		// It came with the new system: it is not the one that was managed.
		now.Previous = nil
	case !now.Previous.Equal(c.Previous):
		return changed(key)
	}
	return nil
}

// mayOverwrite tells whether the plan announced that what a new system brings is overwritten. It
// only holds for a system that the same apply made.
func (c *Change) mayOverwrite() bool {
	return c.after != nil && c.after.installs && c.at.machine != nil && c.at.machine.installed.Load()
}

// showSystem tells what a change has to do with the system of its machine.
func (c *Change) showSystem(text *strings.Builder) {
	switch {
	case c.restarts:
		done := "installed, then "
		if c.Actual != nil {
			done = ""
		}
		fmt.Fprintf(text, "  %sTHE MACHINE RESTARTS to run it: the rest of this host is applied after that\n", done)
	case c.after != nil && c.after.installs && c.object == nil && c.operation == nil:
		fmt.Fprintf(text, "  once %s runs, whatever it brings there: that is overwritten\n", c.after.address)
	case c.after != nil:
		fmt.Fprintf(text, "  once %s runs\n", c.after.address)
	}
}

// showLeftKey tells which key a host is to be declared with once the state no longer has it.
func (c *Change) showLeftKey(text *strings.Builder) {
	successor, ok := c.kind.(resource.Successor)
	if ok && successor.Runs(c.Recorded.Attributes) {
		fmt.Fprintf(text, "  its key is then to be in host_key, to reach the host: %s\n", printable(strings.Join(successor.HostKeys(c.Recorded.Attributes), ", ")))
	}
}

// summaryOfRestarts names the machines that restart, next to the question of the apply.
func (p *Plan) summaryOfRestarts() string {
	var hosts []string
	for _, change := range p.Changes {
		if change.restarts {
			hosts = append(hosts, change.Host)
		}
	}
	if len(hosts) == 0 {
		return ""
	}
	return ", and RESTARTS " + strings.Join(hosts, ", ")
}

// afterSystem returns the address of the system that a change waits for, empty without any.
func (c *Change) afterSystem() string {
	if c.after == nil {
		return ""
	}
	return c.after.address
}
