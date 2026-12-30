// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/state"
)

// Choice tells which hosts a plan is about, and which resources. The other hosts are left as they are, and are not
// contacted, as well as what the providers make that do not run on a chosen host.
type Choice struct {
	// Hosts holds names of hosts; the one of a block is for all its instances. Without
	// any, all of them fit.
	Hosts []string `json:"hosts,omitempty"`
	// Labels holds the values that fit, by name of label: a host needs one of them for
	// each name.
	Labels map[string][]string `json:"labels,omitempty"`
	// Targets holds the addresses of resources, of actions and of modules: only they count,
	// with what they depend on. Without any, all that is on the hosts does.
	Targets []string `json:"targets,omitempty"`
	// Excludes holds the addresses that do not count, nor what depends on them. There are none
	// with targets.
	Excludes []string `json:"excludes,omitempty"`
}

// String returns the options that make the choice.
func (c *Choice) String() string {
	if c == nil {
		return ""
	}
	var parts []string
	for _, name := range c.Hosts {
		parts = append(parts, "-host="+name)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Labels)) {
		for _, value := range c.Labels[name] {
			parts = append(parts, "-label "+name+"="+value)
		}
	}
	for _, target := range c.Targets {
		parts = append(parts, "-target="+target)
	}
	for _, address := range c.Excludes {
		parts = append(parts, "-exclude="+address)
	}
	return strings.Join(parts, " ")
}

// named tells whether a host has one of the names.
func (c *Choice) named(host string) bool {
	return len(c.Hosts) == 0 || slices.ContainsFunc(c.Hosts, func(name string) bool { return isNamed(host, name) })
}

func isNamed(host, name string) bool { return host == name || strings.HasPrefix(host, name+"[") }

// Picks tells whether a host is chosen. It is not known when a label that counts is not.
func (c *Choice) Picks(host *config.Host) (picked, known bool) {
	if c == nil {
		return true, true
	}
	if !c.named(host.Name) {
		return false, true
	}
	labels, complete := host.Labels()
	known = true
	for name, values := range c.Labels {
		value, ok := labels[name]
		if !ok && !complete {
			known = false
		} else if !ok || !slices.Contains(values, value) {
			return false, true
		}
	}
	return known, known
}

// Unmatched returns the options that fit none of the hosts, as they are given.
func (c *Choice) Unmatched(hosts []*config.Host) []string {
	var none []string
	for _, name := range c.Hosts {
		if !slices.ContainsFunc(hosts, func(host *config.Host) bool { return isNamed(host.Name, name) }) {
			none = append(none, "-host="+name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Labels)) {
		for _, value := range c.Labels[name] {
			found := false
			for _, host := range hosts {
				labels, _ := host.Labels()
				one, ok := labels[name]
				found = found || ok && one == value
			}
			if !found {
				none = append(none, "-label "+name+"="+value)
			}
		}
	}
	return none
}

// Choose has the engine leave what is not on the chosen hosts, nil for all of them. Without
// any of them, all is left, for a unit of a stack: the others may have them. It is an error
// otherwise.
func (e *Engine) Choose(choice *Choice, ofUnit bool) { e.choice, e.ofUnit = choice, ofUnit }

func (e *Engine) picks(host *config.Host) bool {
	picked, _ := e.choice.Picks(host)
	return picked
}

// leavesObject tells whether an object of a provider is left out: only the providers that
// run on a chosen host are used.
func (e *Engine) leavesObject(source *config.Source) bool {
	return e.choice.ofHosts() && (source == nil || source.RunOn == nil || source.RunOn.Host == nil || !e.picks(source.RunOn.Host))
}

// wayLeft tells how a provider needs a host that is left out, and is empty when it does not.
func (e *Engine) wayLeft(source *config.Source) string {
	if e.choice == nil {
		return ""
	}
	if on := source.RunOn; on != nil && on.Host != nil && !e.picks(on.Host) {
		return "runs on " + on.Host.Address()
	}
	e.tunnels.mutex.Lock()
	defer e.tunnels.mutex.Unlock()
	for _, name := range source.Tunnels {
		if host := e.tunnels.left[name]; host != "" {
			return "goes through tunnel." + name + " of host." + host
		}
	}
	return ""
}

// lastValue returns what the state has of an object that is left out, if it is what is
// declared, and else tells why it is not.
func (e *Engine) lastValue(running *provider.Provider, declared *config.Resource) (value cty.Value, stale string, diags hcl.Diagnostics) {
	schema := running.Resources[declared.Type]
	unknown := schema.Unknown(declared.Declared)
	recorded := e.before[declared.Address()]
	switch {
	case recorded == nil || recorded.Type != declared.Type:
		return unknown, neverApplied, nil
	case recorded.Tainted || recorded.Unfinished:
		return unknown, "is to be replaced", nil
	}
	saved, diags := running.Upgrade(e.context, declared.Type, recorded.SchemaVersion, recorded.Value)
	if diags.HasErrors() {
		return unknown, "", diags
	}
	wanted, _ := declared.Declared.UnmarkDeep()
	if !fits(&schema.Block, wanted, saved) {
		return unknown, hasChanges, nil
	}
	declared.Secret = keptSecret(schema, declared, recorded)
	return saved, "", nil
}

const (
	neverApplied = "was never applied"
	hasChanges   = "has changes to make"
)

// fits tells whether a saved object is the declared one, as far as it can be known without
// its provider: what the provider writes in another way counts as a change.
func fits(block *provider.Block, declared, saved cty.Value) bool {
	if !declared.IsWhollyKnown() || declared.IsNull() || saved.IsNull() {
		return false
	}
	for name, attribute := range block.Attributes {
		wanted := declared.GetAttr(name)
		if wanted.IsNull() && attribute.Computed {
			continue
		}
		if !wanted.RawEquals(saved.GetAttr(name)) {
			return false
		}
	}
	for name, nested := range block.Blocks {
		if !fitsNested(&nested.Block, declared.GetAttr(name), saved.GetAttr(name)) {
			return false
		}
	}
	return true
}

func fitsNested(block *provider.Block, declared, saved cty.Value) bool {
	if declared.RawEquals(saved) {
		return true
	}
	if declared.IsNull() || saved.IsNull() || !declared.IsKnown() {
		return false
	}
	if declared.Type().IsObjectType() {
		return fits(block, declared, saved)
	}
	if declared.LengthInt() != saved.LengthInt() || declared.Type().IsSetType() {
		return false
	}
	if declared.Type().IsMapType() {
		others := saved.AsValueMap()
		for key, one := range declared.AsValueMap() {
			if other, ok := others[key]; !ok || !fits(block, one, other) {
				return false
			}
		}
		return true
	}
	others := saved.AsValueSlice()
	for i, one := range declared.AsValueSlice() {
		if !fits(block, one, others[i]) {
			return false
		}
	}
	return true
}

// staleTarget tells what the state lacks of a resource that is left out, and is empty when
// it is as it is declared.
func staleTarget(configuration *config.Config, t target, recorded *state.Resource) string {
	switch {
	case recorded == nil || recorded.Type != t.declared.Type:
		return neverApplied
	case recorded.Tainted:
		return "is to be replaced"
	case !t.known || t.object == nil || lastHost(configuration, recorded).Endpoint() != t.host.Endpoint():
		return hasChanges
	case t.object.Content != nil && !t.kept.Content() && t.object.Digest() != digest(recorded):
		return hasChanges
	}
	for name, value := range t.object.Attributes {
		if !t.kept.Attribute(name) && recorded.Attributes[name] != value {
			return hasChanges
		}
	}
	return ""
}

// separateChosen finds what the choice leaves out.
func (e *Engine) separateChosen(configuration *config.Config, recorded *state.State, what scope) hcl.Diagnostics {
	if e.choice == nil {
		return nil
	}
	var diags hcl.Diagnostics
	hosts := maps.Clone(configuration.Hosts)
	picked, chosen := map[string]bool{}, map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(configuration.Hosts)) {
		host := configuration.Hosts[name]
		is, known := e.choice.Picks(host)
		if !known {
			diags = append(diags, failure("Unknown labels", fmt.Errorf("the labels of %s are only known after the apply of something else: choose it with -host", host.Address()), host.Range.Ptr()))
			continue
		}
		if picked[name] = is; is {
			if machine, reachable := reach(host); reachable {
				chosen[machine.Endpoint()] = true
			}
		}
	}
	if diags.HasErrors() {
		return diags
	}
	// A host that is no longer declared can still be named, or has another name now.
	isLast := func(one *state.Resource) bool {
		if is, declared := picked[one.Host]; declared {
			return is
		}
		return chosen[lastHost(configuration, one).Endpoint()] || len(e.choice.Labels) == 0 && e.choice.named(one.Host)
	}
	left := map[string]string{}
	for address, one := range recorded.Resources {
		if hosts[one.Host] == nil {
			hosts[one.Host] = &config.Host{Name: one.Host, Value: cty.EmptyObjectVal}
		}
		if (!what.declared || configuration.Resources[address] == nil) && !isLast(one) {
			left[address] = one.Host
		}
	}
	for address, one := range recorded.Actions {
		if (!what.declared || configuration.Actions[address] == nil) && !isLast(&one.Resource) {
			left[address] = one.Host
		}
	}
	e.values.Lock()
	sources := maps.Clone(e.sources)
	e.values.Unlock()
	for address, one := range recorded.Objects {
		if (!what.declared || configuration.Resources[address] == nil) && e.leavesObject(sources[one.Provider]) {
			left[address] = ""
		}
	}
	if what.declared {
		for address, one := range configuration.Resources {
			if one.Provider != nil && e.leavesObject(one.Provider) || one.Provider == nil && !picked[one.HostName] {
				left[address] = one.HostName
			}
		}
		for address, one := range configuration.Actions {
			if !picked[one.HostName] {
				left[address] = one.HostName
			}
		}
	}
	if none := e.choice.Unmatched(slices.Collect(maps.Values(hosts))); len(none) > 0 && !e.ofUnit {
		return hcl.Diagnostics{failure("Nothing to choose", fmt.Errorf("no host fits %s", strings.Join(none, ", ")), nil)}
	}
	count := 0
	for name := range hosts {
		if picked[name] || configuration.Hosts[name] == nil && e.choice.named(name) && len(e.choice.Labels) == 0 {
			count++
		}
	}
	if e.nothingChosen = count == 0; e.nothingChosen && !e.ofUnit {
		return hcl.Diagnostics{failure("Nothing to choose", fmt.Errorf("no host fits %s together", e.choice), nil)}
	}
	var now *aims
	if e.choice.hasTargets() {
		withChosen, found, diags := e.separateTargets(configuration, recorded, what, left)
		if found == nil {
			return diags
		}
		count, now = 0, found
		for name := range hosts {
			if withChosen[name] {
				count++
			}
		}
		e.aside.mutex.Lock()
		settled, err := e.aside.settle(now)
		e.aside.mutex.Unlock()
		if err != nil {
			return hcl.Diagnostics{failure("Nothing to choose", err, nil)}
		}
		if settled && diags.HasErrors() {
			return diags
		}
	}
	e.keepNeeded(configuration, recorded, what, left)
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	e.aside.left, e.aside.leftHosts = left, len(hosts)-count
	return nil
}

// keepNeeded leaves the former objects of a replacement as long as something that is left
// out needs the one that they were replaced by.
func (e *Engine) keepNeeded(configuration *config.Config, recorded *state.State, what scope, left map[string]string) {
	existing := managed(recorded)
	needed := map[string]bool{}
	for needer, dependsOn := range existing {
		if _, isLeft := left[needer]; isLeft {
			for _, address := range dependsOn {
				needed[address] = true
			}
		}
	}
	for address := range existing {
		if base := formerOf(address); base != "" && what.declared && configuration.Resources[base] != nil && needed[base] {
			left[address] = ""
		}
	}
}

// refuseLeft refuses what is chosen and needs something that is left out, unless the state
// tells that it is as it is declared.
func (e *Engine) refuseLeft(configuration *config.Config, recorded *state.State, what scope, declared, actions []target) hcl.Diagnostics {
	if e == nil || e.choice == nil {
		return nil
	}
	e.aside.mutex.Lock()
	left, data, aims := maps.Clone(e.aside.left), maps.Clone(e.aside.data), e.aside.aims
	e.aside.mutex.Unlock()
	isLeft := func(address string) bool { _, ok := left[address]; return ok }
	var diags hcl.Diagnostics
	claimed := claims(declared)
	if what.removing {
		existing := managed(recorded)
		for _, needer := range slices.Sorted(maps.Keys(existing)) {
			if !isLeft(needer) {
				continue
			}
			for _, address := range existing[needer] {
				one := recorded.Resources[address]
				if isLeft(address) || one == nil && recorded.Objects[address] == nil || what.declared && configuration.Resources[address] != nil {
					continue
				}
				if one != nil && claimed[claim(lastHost(configuration, one).Endpoint(), one.Type, keyOf(one))] {
					continue
				}
				advice := ""
				if aims.left[needer] {
					advice = e.choice.advice(needer)
				}
				diags = append(diags, failure("Left out and needed", fmt.Errorf("%s cannot be removed before %s, which needs it and is left out by %s%s", address, e.withHost(needer, left), e.choice, advice), nil))
			}
		}
	}
	if !what.declared {
		return diags
	}

	stale := map[string]string{}
	for _, t := range declared {
		if isLeft(t.address()) {
			if reason := staleTarget(configuration, t, recorded.Resources[t.address()]); reason != "" {
				stale[t.address()] = reason
			}
			diags = append(diags, e.refuseRenamed(configuration, recorded, t, aims)...)
			continue
		}
		if one := recorded.Resources[t.address()]; one != nil && t.reachable {
			if last := lastHost(configuration, one); last.Endpoint() != t.host.Endpoint() {
				if host := configuration.Hosts[one.Host]; host == nil && !e.choice.named(one.Host) || host != nil && !e.picks(host) {
					diags = append(diags, failure("Left out and needed", fmt.Errorf("%s is still on host.%s, which is left out by %s", t.address(), one.Host, e.choice), t.declared.Range.Ptr()))
				}
			}
		}
	}
	e.values.Lock()
	maps.Copy(stale, e.stale)
	e.values.Unlock()
	needs := func(one *config.Resource) (string, string) {
		list := slices.Concat(one.Dependencies, one.Needs)
		if one.Provider != nil {
			list = append(list, one.Provider.Needs...)
		}
		for _, needed := range list {
			if reason := stale[needed]; reason != "" {
				return needed, reason
			}
		}
		return "", ""
	}
	for before := -1; before != len(stale); {
		before = len(stale)
		for _, address := range slices.Sorted(maps.Keys(data)) {
			one := data[address]
			if aims.data[address] {
				stale[address] = "is not read"
			} else if way := e.wayLeft(one.Provider); way != "" {
				stale[address] = fmt.Sprintf("cannot be read, as its provider %q %s", one.Provider.Name, way)
			} else if needed, _ := needs(one); needed != "" && stale[address] == "" {
				stale[address] = "cannot be read, as it needs " + needed
			}
		}
	}
	refuse := func(address string, one *config.Resource, needed, reason string) {
		advice := ""
		if aims.left[needed] {
			advice = e.choice.advice(needed)
		} else if host := left[needed]; host != "" {
			advice = ". Choose host." + host + " too, with -host"
		}
		diags = append(diags, failure("Left out and needed", fmt.Errorf("%s needs %s, which is left out by %s and %s%s", address, needed, e.choice, reason, advice), one.Range.Ptr()))
	}
	for _, address := range configuration.Order {
		one := configuration.Resources[address]
		if needed, reason := needs(one); needed != "" && !isLeft(address) && !e.aside.has(address) {
			refuse(address, one, needed, reason)
		}
	}
	for _, t := range actions {
		if isLeft(t.address()) || e.aside.has(t.address()) {
			continue
		}
		// A trigger that is left out triggers nothing now.
		values := *t.declared
		values.Dependencies = slices.DeleteFunc(slices.Clone(values.Dependencies), func(one string) bool { return slices.Contains(t.action.Triggers, one) })
		if needed, reason := needs(&values); needed != "" {
			refuse(t.address(), t.declared, needed, reason)
		}
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	e.aside.stale = stale
	return diags
}

// refuseRenamed refuses to choose an object under its former address without the resource that
// takes it: the state would lose it.
func (e *Engine) refuseRenamed(configuration *config.Config, recorded *state.State, t target, aims aims) hcl.Diagnostics {
	if !aims.left[t.address()] || !t.reachable || t.key == "" || recorded.Resources[t.address()] != nil {
		return nil
	}
	var diags hcl.Diagnostics
	object := claim(t.host.Endpoint(), t.declared.Type, t.key)
	for _, address := range slices.Sorted(maps.Keys(recorded.Resources)) {
		one := recorded.Resources[address]
		if configuration.Resources[address] == nil && !e.aside.has(address) && claim(lastHost(configuration, one).Endpoint(), one.Type, keyOf(one)) == object {
			advice := ": choose -target=" + t.address() + " instead"
			if len(e.choice.Excludes) > 0 {
				advice = e.choice.advice(t.address())
			}
			diags = append(diags, failure("Left out and needed", fmt.Errorf("%s becomes %s, which is left out by %s%s", address, t.address(), e.choice, advice), t.declared.Range.Ptr()))
		}
	}
	return diags
}

func (e *Engine) withHost(address string, left map[string]string) string {
	if host := left[address]; host != "" {
		return address + " on host." + host
	}
	return address
}

// leavesOutput tells whether an output keeps its value: something that it comes from is set
// aside, or is left out and not as it is declared.
func (e *Engine) leavesOutput(output *config.Output) bool {
	if e == nil {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	if _, aside := e.aside.items[output.Address()]; aside {
		return true
	}
	return slices.ContainsFunc(output.Needs, func(needed string) bool { return e.aside.stale[needed] != "" })
}

// keptOutputs returns the names of the outputs that keep a value that is not the one that
// they would have: what they come from is left out, or their whole unit is.
func (e *Engine) keptOutputs(configuration *config.Config, given map[string]*state.Output, recorded *state.State) []string {
	if e == nil || e.choice == nil {
		return nil
	}
	var kept []string
	for _, name := range slices.Sorted(maps.Keys(configuration.Outputs)) {
		one, former := given[name], recorded.Outputs[name]
		same := one != nil && former != nil && bytes.Equal(one.Value, former.Value) && bytes.Equal(one.Type, former.Type)
		if e.leavesOutput(configuration.Outputs[name]) || e.nothingChosen && !same {
			kept = append(kept, name)
		}
	}
	return kept
}

// leaveWith leaves something out with something that is.
func (e *Engine) leaveWith(address, with, host string) bool {
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	if _, left := e.aside.left[with]; !left {
		return false
	}
	e.aside.left[address] = host
	return true
}

// LeftOut returns the addresses of what the choice of the hosts leaves out.
func (p *Plan) LeftOut() []string {
	if p.engine == nil {
		return nil
	}
	p.engine.aside.mutex.Lock()
	defer p.engine.aside.mutex.Unlock()
	return slices.Sorted(maps.Keys(p.engine.aside.left))
}

// KeptOutputs returns the names of the outputs that the choice keeps as they were, while
// they would have another value without it.
func (p *Plan) KeptOutputs() []string { return p.keptOutputs }

// countLeft tells what the choice leaves out, in one line, and is empty without any choice.
func (p *Plan) countLeft() string {
	if p.options.Choice == nil {
		return ""
	}
	p.engine.aside.mutex.Lock()
	hosts := p.engine.aside.leftHosts
	p.engine.aside.mutex.Unlock()
	return fmt.Sprintf("Left out by %s: hosts: %d, resources and actions: %d.\n", printable(p.options.Choice.String()), hosts, len(p.LeftOut())) + p.Rest()
}
