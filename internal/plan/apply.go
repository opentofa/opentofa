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

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Apply makes the changes, and calls done after each one, one call at a time.
// The changes of a machine are made one by one, in order, while the machines
// go on at the same time. A failure stops the rest of its machine and what
// depends on it, and the next waves. The state is saved after each change: it always holds those
// already made. The outputs are saved when all went well. The store must be
// locked since before the plan was made.
func (p *Plan) Apply(done func(*Change)) error {
	previous, err := p.order()
	if err != nil {
		return err
	}
	n := len(p.Changes)
	errs, stopped, finished := make([]error, n), make([]bool, n), make([]chan struct{}, n)
	// touched holds the changes that may have changed what depends on them.
	touched := make([]bool, n)
	triggered := func(i, before int) bool {
		operation := p.Changes[i].operation
		return operation != nil && slices.Contains(operation.Triggers, p.Changes[before].Address) && p.Changes[before].triggers()
	}
	for i := range finished {
		finished[i] = make(chan struct{})
	}
	if p.engine != nil {
		p.engine.applying.Store(true)
		defer p.engine.applying.Store(false)
	}
	slots := make(chan struct{}, maxParallel)
	each(n, func(i int) {
		defer close(finished[i])
		for _, before := range previous[i] {
			<-finished[before]
			stopped[i] = stopped[i] || stopped[before]
			if triggered(i, before) {
				p.Changes[i].Action = Run
			}
			// An object of a provider is on no machine: what is there stays.
			touched[i] = touched[i] || touched[before] && p.Changes[before].object == nil && p.Changes[i].follows(p.Changes[before])
		}
		if stopped[i] {
			return
		}
		if p.engine != nil && p.engine.interrupted.Load() {
			stopped[i] = true
			return
		}
		slots <- struct{}{}
		defer func() { <-slots }()
		change := p.Changes[i]
		if err := p.apply(change, touched[i] || change.unanswered != nil, done); err != nil {
			errs[i] = fmt.Errorf("%s: %w", change.Address, err)
			stopped[i] = true
		}
		switch change.Action {
		case Create, Update, Replace, Delete, Run:
			touched[i] = true
		}
	})
	skipped := 0
	for i, change := range p.Changes {
		if stopped[i] && errs[i] == nil && change.Action != None {
			skipped++
		}
	}
	if skipped > 0 {
		errs = append(errs, fmt.Errorf("changes not made because of a failure: %d", skipped))
		if p.engine != nil && p.engine.interrupted.Load() {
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
		given, _, diags := outputs(current)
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

// follows tells whether a change that comes later in the plan depends on
// another one. A removal comes before those of its dependencies.
func (c *Change) follows(other *Change) bool {
	return slices.Contains(c.dependsOn, other.Address) || slices.Contains(other.dependsOn, c.Address)
}

func (c *Change) sharesMachine(other *Change) bool {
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
	if change.Action == Run {
		return p.operate(change, done)
	}
	if change.operation != nil {
		return nil
	}
	if change.object != nil {
		return p.applyObject(change, done)
	}
	if change.deferred != nil {
		if err := p.settle(change, expected); err != nil {
			return err
		}
	}
	found, err := change.run(p.machines, expected)
	if err != nil {
		return err
	}
	// What came with it may have changed since the plan was made.
	leftover := p.broughtBy(change)
	p.mutex.Lock()
	err = p.save(change, found)
	p.mutex.Unlock()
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
// the machine after it.
func (p *Plan) save(change *Change, found *resource.Object) error {
	if found == nil {
		delete(p.state.Resources, change.Address)
		return p.store.Write(p.state)
	}

	digest := ""
	if found.Content != nil {
		var err error
		if digest, err = p.store.PutContent(found.Content); err != nil {
			return err
		}
	}
	resource := &state.Resource{
		Type:       change.at.typeName,
		Host:       change.Host,
		Connection: config.ConnectionSSH,
		Address:    change.at.host.Address,
		User:       change.at.host.User,
		Port:       change.at.host.Port,
		Privileged: change.at.privileged,
		Attributes: found.Attributes,
		Brought:    found.Brought,
		Options:    change.Desired.Options,
		Sensitive:  change.sensitive,
		Adopted:    change.adopted(),
		DependsOn:  change.dependsOn,
	}
	if change.at.host.Local {
		resource.Connection = config.ConnectionLocal
	}
	if change.Recorded != nil {
		resource.Versions = change.Recorded.Versions
	}
	resource.Record(digest, time.Now())
	if !p.setPending(change) && change.Former == "" && change.Recorded != nil && same(change.Recorded, resource) {
		return nil
	}
	delete(p.state.Resources, change.Former)
	p.state.Resources[change.Address] = resource
	return p.store.Write(p.state)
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
	if !expected && !current.Equal(c.Actual) {
		return nil, changed(key)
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
	if !current.Satisfies(c.Desired) {
		return nil, fmt.Errorf("%s is not as declared after the change%s", key, difference(current, c.Desired))
	}
	return current, nil
}

func (c *Change) remove(from place, object *resource.Object, expected bool) error {
	key := object.Attributes[c.kind.Key()]
	current, err := from.read(key, c.Recorded.Brought)
	if err != nil {
		return err
	}
	if !expected && !current.Equal(object) {
		return changed(key)
	}
	return from.remove(key, c.Recorded.Options)
}

func changed(key string) error {
	return fmt.Errorf("%s changed since the plan was made: plan again", key)
}

// difference tells which attributes are not as declared.
func difference(found, desired *resource.Object) string {
	if found == nil {
		return ": it is absent"
	}
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(desired.Attributes)) {
		if got, want := found.Attributes[name], desired.Attributes[name]; got != want {
			fmt.Fprintf(&text, ": %s is %q instead of %q", name, got, want)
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
		a.Address == b.Address && a.User == b.User && a.Port == b.Port && a.Privileged == b.Privileged &&
		a.Sensitive == b.Sensitive && a.Adopted == b.Adopted && maps.Equal(a.Attributes, b.Attributes) && maps.Equal(a.Brought, b.Brought) && maps.Equal(a.Options, b.Options) && slices.Equal(a.DependsOn, b.DependsOn) &&
		slices.Equal(a.Versions, b.Versions)
}
