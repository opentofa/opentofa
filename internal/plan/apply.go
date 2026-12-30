// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// Apply makes the changes, and calls done after each one, one call at a time.
// The changes of a machine are made one by one, in order, while the machines
// go on at the same time. A failure stops the rest of its machine and what
// depends on it. The next waves only start when no more machines of a wave failed than what
// is allowed. The state is saved after each change: it always holds those
// already made. The outputs are saved when all went well. The store must be
// locked since before the plan was made.
func (p *Plan) Apply(done func(*Change)) error {
	tell := done
	done = func(change *Change) {
		change.result = state.Done
		tell(change)
	}
	waves := p.rollOut(p.WaveSize)
	previous, err := p.order(waves)
	if err != nil {
		return err
	}
	if p.engine != nil {
		done, err := p.engine.group.begin()
		if err != nil {
			return err
		}
		defer done()
	}
	// What the changes save goes with a state that already has its form.
	if err := p.store.Convert(); err != nil {
		return err
	}
	n := len(p.Changes)
	// behind holds, for a change that is not made, the one before it that stopped it.
	made := &progress{errs: make([]error, n), stopped: make([]bool, n), behind: make([]int, n)}
	errs, stopped, behind := made.errs, made.stopped, made.behind
	finished := make([]chan struct{}, n)
	// touched holds the changes that may have changed what depends on them.
	touched, expected := make([]bool, n), make([]bool, n)
	triggered := func(i, before int) bool {
		return p.Changes[i].operation != nil && p.Changes[i].causedBy(p.Changes[before])
	}
	for i := range finished {
		finished[i] = make(chan struct{})
	}
	// Not those of the requests: a change makes some while it has a slot.
	slots := make(chan struct{}, cap(p.machines.slots))
	if p.engine != nil {
		slots = p.engine.group.changes
	}
	gates := newGates(p, waves, made)
	each(n, func(i int) {
		defer gates.leave(i)
		defer close(finished[i])
		for _, before := range previous[i] {
			<-finished[before]
			if stopped[before] && !stopped[i] {
				stopped[i], behind[i] = true, before
			}
			if triggered(i, before) {
				p.Changes[i].Action = Run
			}
			touched[i] = touched[i] || touched[before] && p.Changes[before].changesMachine() && p.Changes[i].follows(p.Changes[before]) && !p.Changes[i].followsNew(p.Changes[before])
			if p.Changes[i].former == p.Changes[before].Address {
				// Its object is the one that the new object was compared with.
				touched[i] = touched[i] || expected[before]
			}
			p.Changes[i].afterPurge = p.Changes[i].afterPurge || p.Changes[before].purges() && p.Changes[i].sharesMachine(p.Changes[before])
		}
		start, cause := gates.enter(i)
		if stopped[i] {
			return
		}
		if !start {
			if stopped[i], behind[i] = true, i; cause >= 0 {
				behind[i] = cause
			}
			return
		}
		slots <- struct{}{}
		defer func() { <-slots }()
		// It may have waited for its turn since.
		if p.engine != nil && p.engine.group.IsInterrupted() {
			stopped[i], behind[i] = true, i
			return
		}
		change, began := p.Changes[i], time.Now()
		expected[i] = touched[i]
		host := change.Host
		if change.object != nil {
			host = change.object.hostName()
		}
		logging.Debug("applying a change", "address", change.Address, "action", string(change.Action), "host", host)
		err := p.judged(change, func() error { return p.apply(change, touched[i] || change.unanswered != nil, done) })
		if errors.Is(err, errWaited) {
			stopped[i], behind[i] = true, i
			return
		}
		if change.Action != None || err != nil {
			logging.Info("change applied", "address", change.Address, "action", string(change.Action), "host", host, "failed", err != nil, logging.Since(began))
		}
		if err != nil {
			errs[i], change.result = fmt.Errorf("%s: %w", change.Address, err), state.Failed
			stopped[i], behind[i] = true, i
		} else if p.engine != nil && change.object == nil {
			p.engine.changed(change.Address)
		}
		switch change.Action {
		case Create, Update, Replace, Delete, Run:
			touched[i] = true
		}
	})
	skipped := 0
	var left []string
	for i, change := range p.Changes {
		if !stopped[i] || errs[i] != nil || change.Action == None {
			continue
		}
		if reason := p.lostBefore(i, stopped, behind, errs); reason != "" {
			left = append(left, "  "+change.Address+": "+reason)
			continue
		}
		skipped++
	}
	errs = append(errs, p.judgeRest(errors.Join(errs...) != nil)...)
	errs = append(errs, gates.failures()...)
	if err := p.finish(made); err != nil {
		errs = append(errs, err)
	}
	if len(left) > 0 {
		errs = append(errs, fmt.Errorf("changes not made because of a machine that cannot be reached any more: %d\n%s", len(left), strings.Join(left, "\n")))
	}
	if skipped > 0 {
		errs = append(errs, fmt.Errorf("changes not made because of a failure: %d", skipped))
		if p.engine != nil && p.engine.group.IsInterrupted() {
			errs[len(errs)-1] = fmt.Errorf("interrupted: changes not made: %d", skipped)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if len(p.later) > 0 {
		current, err := p.evaluate()
		if err != nil {
			return err
		}
		given, _, diags := outputs(current, p.state)
		if diags.HasErrors() {
			return withoutPosition(diags)
		}
		p.outputs, p.later = given, nil
	}
	if len(p.changedOutputs()) > 0 {
		p.state.Outputs = p.outputs
		if err := p.store.Write(p.state); err != nil {
			return err
		}
	}
	return p.store.Prune(p.state)
}

// lostBefore tells why a change was not made when a machine was lost before it, and is
// empty when something else stopped it.
func (p *Plan) lostBefore(i int, stopped []bool, behind []int, errs []error) string {
	direct, first := behind[i], i
	for behind[first] != first {
		first = behind[first]
	}
	var unreachable *transport.Unreachable
	if !errors.As(errs[first], &unreachable) {
		return ""
	}
	change, before := p.Changes[i], p.Changes[direct]
	switch {
	case change.sharesMachine(p.Changes[first]):
		return "it is on the same machine as " + p.Changes[first].Address
	case change.follows(before):
		return "it needs " + before.Address
	}
	for j, other := range p.Changes[:i] {
		if stopped[j] && change.follows(other) {
			return "it needs " + other.Address
		}
	}
	return "it comes after " + before.Address
}

// follows tells whether a change that comes later in the plan depends on
// another one. A removal comes before those of its dependencies.
func (c *Change) follows(other *Change) bool {
	return slices.Contains(c.dependsOn, other.Address) || slices.Contains(other.dependsOn, c.Address) || c.followsNew(other) || c.waitsFor(other)
}

// changesMachine tells whether a change may change what is on a machine. An object of
// a provider is on none, unless its provider runs there.
func (c *Change) changesMachine() bool { return c.object == nil || c.object.source.RunOn != nil }

func (c *Change) sharesMachine(other *Change) bool {
	unknown := c.object == nil && other.object == nil && (c.at.machine == nil || other.at.machine == nil)
	if (c.checksHealth() || other.checksHealth() || unknown) && c.Host == other.Host && c.Host != "" {
		// How to reach it may only be known during the apply.
		return true
	}
	for _, a := range []place{c.at, c.before} {
		for _, b := range []place{other.at, other.before} {
			if a.machine != nil && a.machine == b.machine {
				return true
			}
		}
	}
	return false
}

func (p *Plan) apply(change *Change, expected bool, done func(*Change)) error {
	if change.Action != None || expected {
		// A change that could not be saved is not made.
		if err := p.store.Ready(); err != nil {
			return err
		}
	}
	if change.onlyRecords {
		return p.recordFound(change, done)
	}
	if change.Action == Run {
		return p.operate(change, done)
	}
	if change.operation != nil {
		return p.keepAction(change, done)
	}
	if p.goneAlready(change) {
		return nil
	}
	if change.object != nil {
		return p.engine.fromMachine(change.object.source, p.applyObject(change, done))
	}
	if change.deferred != nil {
		if err := p.settle(change, expected); err != nil {
			return err
		}
	}
	release, err := p.hold(change)
	if err != nil {
		return err
	}
	defer release()
	if change.Desired != nil {
		// What it needs may have been made since the plan.
		p.mutex.Lock()
		change.at.needed = p.neededBy(p.configuration, change.at.host, change.kind, change.Desired.Attributes)
		p.mutex.Unlock()
	}
	if kind, ok := change.kind.(resource.Successor); ok && change.restarts {
		return p.succeed(change, kind, expected, done)
	}
	found, err := change.run(p.machines, expected)
	if err != nil {
		return err
	}
	// What came with it may have changed since the plan was made.
	leftover := p.broughtBy(change)
	err = p.record(func() (bool, error) { return p.save(change, found) })
	if err == nil && len(leftover) > 0 {
		err = p.prune(change, leftover)
	}
	if err != nil {
		return err
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if change.Action != None {
		done(change)
	}
	return nil
}

// save records a change that was made in the state, with the object found on
// the machine after it. It tells whether the state has something else, which is to be
// written.
func (p *Plan) save(change *Change, found *resource.Object) (bool, error) {
	if found == nil {
		delete(p.state.Resources, change.Address)
		p.setPending(change)
		return true, nil
	}

	digest := ""
	if found.Content != nil {
		var err error
		if digest, err = p.store.PutContent(found.Content); err != nil {
			return false, err
		}
	}
	resource := change.at.recorded(change.Host)
	resource.Attributes, resource.Brought, resource.Options = found.Attributes, found.Brought, change.Desired.Options
	resource.Spared = change.rules.Spared
	resource.Matches = change.at.matches.Expressions()
	resource.Sensitive, resource.Adopted, resource.DependsOn = change.sensitive, change.adopted(), change.dependsOn
	if change.Recorded != nil {
		resource.Versions, resource.FormerKeys = change.Recorded.Versions, change.Recorded.FormerKeys
	}
	if change.restarts {
		resource.FormerKeys = strings.Fields(change.at.host.Keys)
	}
	resource.Record(digest, time.Now())
	if !p.setPending(change) && change.Former == "" && change.Recorded != nil && same(change.Recorded, resource) {
		return false, nil
	}
	delete(p.state.Resources, change.Former)
	p.state.Resources[change.Address] = resource
	p.keepFormer(change)
	return true, nil
}

// run changes the machine and returns the object it then has. It refuses when
// the machine is no longer as it was when the plan was made: a change that was
// not shown is never made. After a change it depends on, a difference is
// expected instead: a package brings files and services.
func (c *Change) run(machines *machines, expected bool) (*resource.Object, error) {
	switch c.Action {
	case Delete:
		return nil, c.remove(c.at, c.Actual, expected)
	case Forget:
		return nil, nil
	case None:
		if !expected {
			return c.Actual, nil
		}
	}
	key := c.Desired.Attributes[c.kind.Key()]
	current, err := c.at.read(key, c.brought)
	if err != nil {
		return nil, err
	}
	if !expected && !c.rest(current).Equal(c.rest(c.Actual)) {
		return nil, changed(key)
	}
	// Whatever changed before, nothing is erased that the plan did not show.
	if current.Loses() != c.Actual.Loses() {
		return nil, changed(key)
	}
	// The machine could not tell when the plan was made.
	c.keeps = c.keeps || c.unanswered != nil && current != nil && c.target.kept != nil
	if err := c.rebase(current); err != nil {
		return nil, err
	}
	if c.unanswered != nil && c.Recorded == nil {
		c.foreign = current != nil
	}
	if c.Previous == nil && (current.Satisfies(c.Desired) || c.createOnly && current != nil) {
		return current, nil
	}
	undo := c.undoOf(current)
	err = machines.protect(c.at, c.rollback, undo, func() error {
		current, err = c.make(key, current, expected)
		return err
	})
	if err != nil {
		return nil, err
	}
	c.undo = undo
	return current, nil
}

// make changes the machine, given the object it has, and returns the new one.
func (c *Change) make(key string, current *resource.Object, expected bool) (*resource.Object, error) {
	if c.Previous != nil {
		if err := c.remove(c.before, c.Previous, expected); err != nil {
			return nil, err
		}
		if c.inPlace {
			current = nil
		}
	}
	if current.Satisfies(c.Desired) {
		return current, nil
	}
	brought, err := c.at.write(c.Desired)
	if err != nil {
		return nil, err
	}
	if brought == nil {
		brought = map[string]string{}
	}
	maps.Copy(brought, c.brought)
	if c.Action == None {
		c.Action = Update
	}
	if current, err = c.at.read(key, brought); err != nil {
		return nil, err
	}
	if found, desired := c.rest(current), c.rest(c.Desired); !found.Satisfies(desired) {
		return nil, fmt.Errorf("%s is not as declared after the change%s", key, c.difference(found, desired))
	}
	return current, nil
}

func (c *Change) remove(from place, object *resource.Object, expected bool) error {
	key := object.Attributes[c.kind.Key()]
	current, err := from.read(key, c.Recorded.Brought)
	if err != nil {
		return err
	}
	if current == nil && c.afterPurge {
		return nil
	}
	if !expected && !from.matches.Erase(current).Equal(from.matches.Erase(object)) {
		return changed(key)
	}
	return from.remove(key, c.deletion())
}

func changed(key string) error {
	return fmt.Errorf("%s changed since the plan was made: plan again", key)
}

// difference tells what is not as declared after the change.
func (c *Change) difference(found, desired *resource.Object) string {
	if found == nil {
		return ": it is absent"
	}
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(desired.Attributes)) {
		if got, want := found.Attributes[name], desired.Attributes[name]; got != want {
			fmt.Fprintf(&text, ": %s is %q instead of %q", name, got, want)
		}
	}
	if desired.Content != nil && string(found.Content) != string(desired.Content) {
		for name, argument := range c.kind.Arguments() {
			if argument.Content {
				fmt.Fprintf(&text, ": %s was written and the machine already has something else. If a part of it changes by itself, tell which one with ignore_matches, in the lifecycle of the resource", name)
			}
		}
	}
	return text.String()
}

// adopted tells whether the object was there before it was managed. Moving a
// resource to another object starts again.
func (c *Change) adopted() bool {
	if c.Recorded == nil || c.Action == Replace {
		return c.foreign
	}
	return c.Recorded.Adopted
}

func same(a, b *state.Resource) bool {
	return a.Type == b.Type && a.Host == b.Host && a.Connection == b.Connection &&
		a.Address == b.Address && a.User == b.User && a.Port == b.Port && slices.Equal(a.HostKey, b.HostKey) && a.Privileged == b.Privileged &&
		a.Sensitive == b.Sensitive && a.Adopted == b.Adopted && a.Spared == b.Spared && a.Tainted == b.Tainted && maps.Equal(a.Attributes, b.Attributes) && maps.Equal(a.Brought, b.Brought) && maps.Equal(a.Options, b.Options) && maps.EqualFunc(a.Matches, b.Matches, slices.Equal) && slices.Equal(a.DependsOn, b.DependsOn) &&
		slices.Equal(a.FormerKeys, b.FormerKeys) && slices.Equal(a.Versions, b.Versions)
}
