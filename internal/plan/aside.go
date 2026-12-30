// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// Away is a machine that cannot be reached, whose resources are set aside.
type Away struct {
	// Endpoint identifies the machine, and Hosts are the names that it has.
	Endpoint string   `json:"endpoint"`
	Hosts    []string `json:"hosts,omitempty"`
	// Reason is what ssh told.
	Reason string `json:"reason"`
}

// Name returns how to name the machine: its hosts, or its address without any.
func (a Away) Name() string {
	if len(a.Hosts) == 0 {
		return strings.TrimSuffix(a.Endpoint, ":0")
	}
	return strings.Join(a.Hosts, ", ")
}

// Aside is something that the plan leaves as it is, because of a machine that cannot be
// reached: nothing is told about what it would become.
type Aside struct {
	Address string `json:"address"`
	Host    string `json:"host,omitempty"`
	// Endpoint is the one of the machine, and Reason tells how it is concerned, empty
	// when it is simply there.
	Endpoint string `json:"endpoint"`
	Reason   string `json:"reason,omitempty"`
}

// asides is what an engine knows of the machines that cannot be reached, and of what is
// left as it is because of them. The configuration is evaluated again each time there is
// more of it, until nothing changes.
type asides struct {
	// tolerant tells to set aside a machine that cannot be reached. Otherwise, it stops
	// the plan, unless it was already away.
	tolerant bool
	// tell gives the machines that are found to the group, nil without any.
	tell func(Away)

	mutex sync.Mutex
	// planned tells that the plan is made: nothing more is set aside.
	planned bool
	// away holds the reasons by endpoint, and held the names of the providers whose
	// machine is to be reached with the others, before the next evaluation.
	away map[string]string
	held map[string]bool
	// found grows with what is found, and seen is what it was before the last evaluation.
	found, seen int
	items       map[string]Aside
	// left holds the hosts, by address, of what a choice leaves out, and leftHosts is the
	// number of hosts that it leaves. stale tells what the state lacks of some of it.
	left      map[string]string
	leftHosts int
	stale     map[string]string
	aims      aims
	// data holds the data sources by address.
	data map[string]*config.Resource
}

// SetAside has the engine set aside the machines that cannot be reached, with all that
// depends on them, instead of failing. Those that are given are taken for unreachable
// without being tried: then no other one is set aside.
func (e *Engine) SetAside(away []Away) {
	e.aside.away, e.aside.tolerant = map[string]string{}, away == nil
	if away == nil && e.group != nil {
		// The units of a stack do not each wait for the same machine.
		away = e.group.known()
		e.aside.tell = e.group.lose
	}
	for _, one := range away {
		e.aside.away[one.Endpoint] = one.Reason
	}
}

// note keeps that a machine cannot be reached, if an error tells it. It tells whether
// the machine is set aside.
func (a *asides) note(host transport.Host, err error) bool {
	var unreachable *transport.Unreachable
	if a == nil || !errors.As(err, &unreachable) {
		return false
	}
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if _, known := a.away[host.Endpoint()]; known {
		return true
	}
	if !a.tolerant || a.planned {
		return false
	}
	a.away[host.Endpoint()] = unreachable.Error()
	a.found++
	if a.tell != nil {
		a.tell(Away{Endpoint: host.Endpoint(), Reason: unreachable.Error()})
	}
	return true
}

// reason tells why a machine is set aside.
func (a *asides) reason(host transport.Host) (string, bool) {
	if a == nil || host.Local {
		return "", false
	}
	a.mutex.Lock()
	defer a.mutex.Unlock()
	reason, away := a.away[host.Endpoint()]
	return reason, away
}

// unsettled tells that something was found since the last evaluation started: there will
// be another one, and the errors of this one may come from what is missing.
func (a *asides) unsettled() bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.found != a.seen
}

// again asks for another evaluation.
func (a *asides) again() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.found++
}

func (a *asides) begin() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.seen, a.data = a.found, map[string]*config.Resource{}
}

// read keeps a data source that is declared.
func (a *asides) read(address string, source *config.Resource) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.data == nil {
		a.data = map[string]*config.Resource{}
	}
	a.data[address] = source
}

func (a *asides) has(address string) bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.leaves(address)
}

// leaves tells whether something is set aside or left out. The caller holds the mutex.
func (a *asides) leaves(address string) bool {
	_, aside := a.items[address]
	_, left := a.left[address]
	return aside || left || a.aims.data[address]
}

// Again tells whether the configuration is to be evaluated again: some machines could not
// be reached, or are yet to be tried, and what was missing may have made errors.
func (e *Engine) Again() bool {
	e.tryHeld()
	if !e.aside.unsettled() {
		return false
	}
	e.aside.begin()
	return true
}

// errAway reports what a machine that is set aside, or that is yet to be tried, has.
var errAway = errors.New("its machine is not reached")

// Load loads a configuration that the engine evaluates, again as long as its errors may
// come from machines that were found to be away since.
func (e *Engine) Load(load func() (*config.Config, hcl.Diagnostics)) (*config.Config, hcl.Diagnostics) {
	for {
		configuration, diags := load()
		if !diags.HasErrors() || !e.Again() {
			return configuration, diags
		}
	}
}

// way is a machine that a provider needs: the one that it runs on, or the one of a tunnel.
type way struct {
	host transport.Host
	text string
}

func (e *Engine) waysOf(source *config.Source) []way {
	if on := source.RunOn; on != nil {
		if place, known := e.placementOf(source); known && !place.host.Local && on.Host != nil {
			return []way{{place.host, "runs on " + on.Host.Address()}}
		}
		return nil
	}
	e.tunnels.mutex.Lock()
	defer e.tunnels.mutex.Unlock()
	var ways []way
	for _, name := range source.Tunnels {
		if through, ok := e.tunnels.through[name]; ok {
			ways = append(ways, way{through, "goes through tunnel." + name})
		}
	}
	return ways
}

// without tells that a provider cannot be used: a machine that it needs is set aside, or
// is yet to be reached. Once one is away, the next ones are tried together, or each one
// that is off would cost a timeout.
func (e *Engine) without(source *config.Source) bool {
	if e.wayLeft(source) != "" {
		return true
	}
	e.aside.mutex.Lock()
	none := len(e.aside.away) == 0
	e.aside.mutex.Unlock()
	if none {
		return false
	}
	for _, one := range e.waysOf(source) {
		if _, away := e.aside.reason(one.host); away {
			return true
		}
	}
	if !e.untried(source) {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	if !e.aside.tolerant || e.aside.planned {
		return false
	}
	if !e.aside.held[source.Name] {
		if e.aside.held == nil {
			e.aside.held = map[string]bool{}
		}
		e.aside.held[source.Name] = true
		e.aside.found++
	}
	return true
}

// untried tells whether a machine that a provider needs was not reached yet.
func (e *Engine) untried(source *config.Source) bool {
	if sent := e.senders.of(source.Name); sent != nil {
		return !sent.tried.Load()
	}
	for _, one := range e.tunnels.of(source.Name) {
		if !one.Tried() {
			return true
		}
	}
	return false
}

// tryHeld reaches the machines of the providers that were held, all together.
func (e *Engine) tryHeld() {
	e.aside.mutex.Lock()
	names := slices.Sorted(maps.Keys(e.aside.held))
	e.aside.held = nil
	e.aside.mutex.Unlock()
	each(len(names), func(i int) {
		e.group.waiting <- struct{}{}
		defer func() { <-e.group.waiting }()
		if sent := e.senders.of(names[i]); sent != nil {
			sent.try(e)
		}
		for _, one := range e.tunnels.of(names[i]) {
			_ = one.Reach()
		}
		e.values.Lock()
		source := e.sources[names[i]]
		e.values.Unlock()
		e.lostWay(source)
	})
}

// lostWay keeps that a machine that a provider needs cannot be reached, or is lost, and
// tells whether the provider is then set aside.
func (e *Engine) lostWay(source *config.Source) bool {
	if sent := e.senders.of(source.Name); sent != nil {
		return sent.tried.Load() && e.aside.note(sent.host, sent.failure())
	}
	lost := false
	for name, one := range e.tunnels.of(source.Name) {
		e.tunnels.mutex.Lock()
		through := e.tunnels.through[name]
		e.tunnels.mutex.Unlock()
		lost = e.aside.note(through, one.Err()) || lost
	}
	return lost
}

// fromMachine gives its type to the error of a provider whose machine cannot be reached, or
// was lost.
func (e *Engine) fromMachine(source *config.Source, err error) error {
	if err == nil {
		return nil
	}
	var causes []error
	if sent := e.senders.of(source.Name); sent != nil && sent.tried.Load() {
		causes = append(causes, sent.failure())
	}
	for _, one := range e.tunnels.of(source.Name) {
		causes = append(causes, one.Err())
	}
	var unreachable *transport.Unreachable
	if errors.As(errors.Join(causes...), &unreachable) {
		return &transport.Unreachable{Lost: unreachable.Lost, Err: err}
	}
	return err
}

// scope tells what a plan does, for what is set aside.
type scope struct {
	// declared tells that it makes what is declared, and removing that it removes what
	// no longer is.
	declared, removing bool
	// shape changes the configuration each time it is evaluated, nil for nothing.
	shape func(*config.Config) *config.Config
}

// around makes a plan. When the engine sets aside the machines that cannot be reached,
// it is made again as long as there is another one.
func around(configuration *config.Config, store *state.Store, connect Connect, what scope, compute func(*config.Config, *machines) (*Plan, hcl.Diagnostics)) (made *Plan, diags hcl.Diagnostics) {
	engine := engineOf(configuration)
	reached := newMachines(connect).limit(engine)
	defer func() {
		switch {
		case diags.HasErrors():
			_ = reached.close()
		case made != nil && engine != nil:
			made.options.NoRefresh = engine.fromState
		}
	}()
	if what.shape != nil {
		configuration = what.shape(configuration)
	}
	recorded, err := savedState(configuration, store)
	if err != nil {
		return nil, hcl.Diagnostics{failure("Cannot read the state", err, nil)}
	}
	reached.trust.learn(configuration, recorded)
	if engine == nil || !engine.aside.tolerant && len(engine.aside.away) == 0 && engine.choice == nil {
		return compute(configuration, reached)
	}
	for {
		if configuration, diags = engine.survey(configuration, recorded, reached, what); diags.HasErrors() {
			return nil, diags
		}
		plan, diags := compute(configuration, reached)
		if engine.aside.unsettled() {
			continue
		}
		if !diags.HasErrors() {
			engine.aside.mutex.Lock()
			engine.aside.planned = true
			engine.aside.mutex.Unlock()
			plan.keepAside(configuration, what)
			plan.options.Choice = engine.choice
		}
		return plan, diags
	}
}

// survey reaches the machines, and finds what is to be set aside.
func (e *Engine) survey(configuration *config.Config, recorded *state.State, reached *machines, what scope) (*config.Config, hcl.Diagnostics) {
	for {
		if diags := e.separateChosen(configuration, recorded, what); diags.HasErrors() {
			return configuration, diags
		}
		e.tryHeld()
		if e.aside.tolerant {
			e.probe(configuration, recorded, reached, what)
		}
		changed := e.follow(configuration, recorded, what)
		if !changed && !e.aside.unsettled() {
			return configuration, nil
		}
		e.aside.begin()
		again, diags := configuration.Again()
		if diags.HasErrors() {
			if e.aside.unsettled() {
				continue
			}
			return again, diags
		}
		if configuration = again; what.shape != nil {
			configuration = what.shape(configuration)
		}
	}
}

// probe reaches all the machines that the plan needs, but those of what is set aside.
func (e *Engine) probe(configuration *config.Config, recorded *state.State, reached *machines, what scope) {
	hosts := map[string]transport.Host{}
	add := func(address string, host transport.Host) {
		if !e.aside.has(address) {
			hosts[host.Endpoint()] = host
		}
	}
	if what.declared {
		declared, _ := targets(configuration)
		actions, _ := actionTargets(configuration)
		for _, t := range slices.Concat(declared, actions) {
			if t.reachable {
				add(t.address(), t.host)
			}
		}
	}
	for address, one := range recorded.Resources {
		add(address, lastHost(configuration, one))
	}
	list := slices.Collect(maps.Values(hosts))
	each(len(list), func(i int) { _, _ = reached.get(list[i]) })
}

// follow sets aside what depends on the machines that are away. It tells whether there is
// more of it than before.
func (e *Engine) follow(configuration *config.Config, recorded *state.State, what scope) bool {
	e.aside.mutex.Lock()
	away, before := maps.Clone(e.aside.away), maps.Clone(e.aside.items)
	data := e.aside.data
	e.aside.mutex.Unlock()
	if len(away) == 0 {
		return false
	}
	if before == nil {
		before = map[string]Aside{}
	}
	e.values.Lock()
	sources := maps.Clone(e.sources)
	e.values.Unlock()
	e.aside.mutex.Lock()
	left := maps.Clone(e.aside.left)
	e.aside.mutex.Unlock()
	f := &follower{left: left, engine: e, configuration: configuration, recorded: recorded, what: what, away: away, sources: sources, data: data, items: before}
	count := len(before)
	f.run()
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	e.aside.items = f.items
	return len(f.items) > count
}

// follower finds what depends on the machines that are away.
type follower struct {
	engine        *Engine
	configuration *config.Config
	recorded      *state.State
	what          scope
	away          map[string]string
	sources       map[string]*config.Source
	data          map[string]*config.Resource
	items         map[string]Aside
	left          map[string]string
}

func (f *follower) run() {
	var declared, actions []target
	if f.what.declared {
		// Their mistakes are told with the plan.
		declared, _ = targets(f.configuration)
		actions, _ = actionTargets(f.configuration)
	}
	all := slices.Concat(declared, actions)
	claimed, owners := claims(declared), ownersOf(f.configuration, f.recorded)
	needers := map[string][]string{}
	for address, dependsOn := range managed(f.recorded) {
		for _, needed := range dependsOn {
			needers[needed] = append(needers[needed], address)
		}
	}
	for _, list := range needers {
		slices.Sort(list)
	}
	existing := slices.Sorted(maps.Keys(managed(f.recorded)))
	for before := -1; before != len(f.items); {
		before = len(f.items)
		for _, t := range all {
			if t.reachable {
				f.onMachine(t.address(), t.declared.HostName, t.host, "")
			}
			f.needs(t.address(), t.declared.HostName, slices.Concat(t.declared.Dependencies, t.declared.Needs))
		}
		if f.what.declared {
			for _, address := range f.configuration.Order {
				if one := f.configuration.Resources[address]; one.Provider != nil {
					f.withProvider(address, one.Provider.Name)
					f.needs(address, "", slices.Concat(one.Dependencies, one.Needs))
				}
			}
			for _, name := range slices.Sorted(maps.Keys(f.configuration.Outputs)) {
				one := f.configuration.Outputs[name]
				f.needs(one.Address(), "", one.Needs)
			}
		}
		for _, address := range slices.Sorted(maps.Keys(f.data)) {
			one := f.data[address]
			f.withProvider(address, one.Provider.Name)
			f.needs(address, "", slices.Concat(one.Dependencies, one.Needs))
		}
		for _, address := range existing {
			f.former(address, needers, claimed)
		}
		for address, one := range f.recorded.Actions {
			if f.what.declared && f.configuration.Actions[address] == nil {
				f.onMachine(address, one.Host, lastHost(f.configuration, &one.Resource), "")
				f.instances(address, one.Host)
			}
		}
		for _, t := range declared {
			if t.reachable && t.key != "" && f.aside(t.address()) {
				for _, owner := range owners[claim(t.host.Endpoint(), t.declared.Type, t.key)] {
					if f.configuration.Resources[owner] == nil {
						f.add(owner, f.recorded.Resources[owner].Host, f.items[t.address()].Endpoint, "it becomes "+t.address())
					}
				}
			}
		}
	}
}

// former looks at something that the state has.
func (f *follower) former(address string, needers map[string][]string, claimed map[string]bool) {
	recorded, object := f.recorded.Resources[address], f.recorded.Objects[address]
	isDeclared := f.what.declared && f.configuration.Resources[address] != nil
	host, isClaimed := "", false
	if recorded != nil {
		last := lastHost(f.configuration, recorded)
		if host = recorded.Host; isDeclared {
			f.onMachine(address, host, last, "it is still on host."+host)
		} else {
			f.onMachine(address, host, last, "")
			isClaimed = claimed[claim(last.Endpoint(), recorded.Type, keyOf(recorded))]
		}
	}
	if isDeclared {
		return
	}
	if object != nil {
		f.withProvider(address, object.Provider)
	}
	if !f.what.removing {
		return
	}
	if f.instances(address, host); isClaimed {
		// Its object stays, under another address.
		return
	}
	// What is removed goes after what needs it.
	needed := needers[address]
	if base := formerOf(address); base != "" {
		if f.aside(base) {
			f.add(address, host, f.items[base].Endpoint, "it goes after "+base)
		}
		needed = slices.Concat(needed, needers[base])
	}
	for _, one := range needed {
		if one != address && f.aside(one) {
			f.add(address, host, f.items[one].Endpoint, one+", which needs it, is set aside")
		}
	}
}

func (f *follower) aside(address string) bool {
	_, ok := f.items[address]
	return ok
}

func (f *follower) add(address, host, endpoint, reason string) {
	if _, left := f.left[address]; !left && !f.aside(address) {
		f.items[address] = Aside{Address: address, Host: host, Endpoint: endpoint, Reason: reason}
	}
}

func (f *follower) onMachine(address, name string, host transport.Host, reason string) {
	if _, away := f.away[host.Endpoint()]; away && !host.Local {
		f.add(address, name, host.Endpoint(), reason)
	}
}

// needs sets something aside with what it depends on. When nothing declared is made, the
// values of the resources are those of the state: only the data sources are missing.
func (f *follower) needs(address, host string, needed []string) {
	for _, one := range needed {
		if f.aside(one) && one != address && (f.what.declared || f.data[one] != nil) {
			f.add(address, host, f.items[one].Endpoint, "it needs "+one)
			return
		}
	}
}

// withProvider sets something aside with its provider.
func (f *follower) withProvider(address, name string) {
	source := f.sources[name]
	if source == nil {
		return
	}
	host := ""
	if on := source.RunOn; on != nil && on.Host != nil {
		host = on.Host.Name
	}
	for _, one := range f.engine.waysOf(source) {
		if _, away := f.away[one.host.Endpoint()]; away {
			f.add(address, host, one.host.Endpoint(), fmt.Sprintf("its provider %q %s", name, one.text))
		}
	}
	for _, needed := range source.Needs {
		if f.aside(needed) && (f.what.declared || f.data[needed] != nil) {
			f.add(address, host, f.items[needed].Endpoint, fmt.Sprintf("its provider %q needs %s", name, needed))
		}
	}
}

// instances sets aside what may be an instance of a block whose number of instances is
// not known, as it comes from what is set aside.
func (f *follower) instances(address, host string) {
	if pattern, ok := patternOf(f.items, address); ok {
		f.add(address, host, f.items[pattern].Endpoint, "its block has instances that are not known, "+pattern)
	}
}

// patternOf returns the block without known instances that an address may belong to.
func patternOf(items map[string]Aside, address string) (string, bool) {
	for _, pattern := range slices.Sorted(maps.Keys(items)) {
		if strings.Contains(pattern, unknownKey) && isInstance(pattern, address) {
			return pattern, true
		}
	}
	return "", false
}

// unknownKey is in the address of what stands for instances that are not known.
const unknownKey = "[?]"

// isInstance tells whether an address is the one of a block, with any keys where they are
// not known.
func isInstance(pattern, address string) bool {
	parts := strings.Split(pattern, unknownKey)
	for i, part := range parts {
		rest, ok := strings.CutPrefix(address, part)
		if !ok {
			return false
		}
		if i == len(parts)-1 {
			return rest == ""
		}
		length := keyLength(rest)
		if length == 0 {
			return false
		}
		address = rest[length:]
	}
	return false
}

// keyLength returns the length of the key that a text starts with, such as [0] or ["a"],
// and 0 without any.
func keyLength(text string) int {
	inside, ok := strings.CutPrefix(text, "[")
	if !ok {
		return 0
	}
	length := strings.IndexByte(inside, ']')
	if quoted, err := strconv.QuotedPrefix(inside); err == nil {
		length = len(quoted)
	}
	if length < 1 || !strings.HasPrefix(inside[length:], "]") {
		return 0
	}
	return length + 2
}

// ownersOf returns the addresses that the state has for each object of a machine.
func ownersOf(configuration *config.Config, recorded *state.State) map[string][]string {
	owners := map[string][]string{}
	for _, address := range slices.Sorted(maps.Keys(recorded.Resources)) {
		one := recorded.Resources[address]
		object := claim(lastHost(configuration, one).Endpoint(), one.Type, keyOf(one))
		owners[object] = append(owners[object], address)
	}
	return owners
}

// separate returns what is to be compared, then what is set aside.
func separate(engine *Engine, list []target) (kept, aside []target) {
	for _, t := range list {
		if engine.leaves(t.address()) {
			aside = append(aside, t)
		} else {
			kept = append(kept, t)
		}
	}
	return kept, aside
}

// leaves tells whether something is set aside.
func (e *Engine) leaves(address string) bool { return e != nil && e.aside.has(address) }

// leavesSome tells whether something is set aside.
func (e *Engine) leavesSome() bool {
	if e == nil {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	return len(e.aside.items)+len(e.aside.left) > 0
}

// leavesState tells it of what only the state may have.
func (e *Engine) leavesState(address string) bool {
	if e == nil {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	if e.aside.leaves(address) {
		return true
	}
	_, ok := patternOf(e.aside.items, address)
	return ok
}

// leavesConditions tells whether conditions are about something set aside.
func (e *Engine) leavesConditions(moment config.Moment, result *config.Result) bool {
	return e.leaves(moment.Address) || slices.ContainsFunc(result.Needs, e.leaves)
}

// endpointOf returns the machine that something is set aside for.
func (e *Engine) endpointOf(address string, others []Aside) string {
	for _, one := range others {
		if one.Address == address {
			return one.Endpoint
		}
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	return e.aside.items[address].Endpoint
}

// keepAside puts in the plan what was set aside.
func (p *Plan) keepAside(configuration *config.Config, what scope) {
	a := &p.engine.aside
	a.mutex.Lock()
	defer a.mutex.Unlock()
	names := map[string][]string{}
	add := func(name string, host transport.Host) {
		if _, away := a.away[host.Endpoint()]; away && !host.Local {
			names[host.Endpoint()] = union(names[host.Endpoint()], []string{"host." + name})
		}
	}
	for name, one := range configuration.Hosts {
		if host, known := reach(one); known {
			add(name, host)
		}
	}
	for _, one := range p.state.Resources {
		add(one.Host, lastHost(configuration, one))
	}
	used := map[string]bool{}
	for _, address := range slices.Sorted(maps.Keys(a.items)) {
		one := a.items[address]
		if !what.declared && a.data[address] != nil {
			// It is only read for what is declared.
			continue
		}
		if name, isOutput := strings.CutPrefix(address, "output."); isOutput && configuration.Outputs[name] == nil {
			continue
		}
		if !isOutputOrData(a, address) && configuration.Resources[address] == nil && configuration.Actions[address] == nil &&
			p.state.Resources[address] == nil && p.state.Objects[address] == nil && p.state.Actions[address] == nil {
			// The configuration no longer has this instance: it stands for the others.
			continue
		}
		p.aside = append(p.aside, one)
	}
	for _, one := range p.aside {
		used[one.Endpoint] = true
	}
	slices.SortFunc(p.aside, func(a, b Aside) int { return strings.Compare(a.Address, b.Address) })
	for _, endpoint := range slices.Sorted(maps.Keys(a.away)) {
		if used[endpoint] || !a.tolerant {
			p.away = append(p.away, Away{Endpoint: endpoint, Hosts: names[endpoint], Reason: a.away[endpoint]})
		}
	}
}

func isOutputOrData(a *asides, address string) bool {
	return strings.HasPrefix(address, "output.") || a.data[address] != nil
}

// Away returns the machines that could not be reached.
func (p *Plan) Away() []Away { return p.away }

// Aside returns what the plan leaves as it is because of them.
func (p *Plan) Aside() []Aside { return p.aside }

// AsideOutputs returns the names of the outputs among them.
func (p *Plan) AsideOutputs() []string {
	var names []string
	for _, one := range p.aside {
		if name, ok := strings.CutPrefix(one.Address, "output."); ok {
			names = append(names, name)
		}
	}
	return names
}
