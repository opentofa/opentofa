// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Apply makes the changes, and calls done after each one, one call at a time.
// The changes of a machine are made one by one, in order, while the machines
// go on at the same time. A failure stops the rest of its machine and what
// depends on it. The state is saved after each change: it always holds those
// already made. The store must be locked since before the plan was made.
func (p *Plan) Apply(done func(*Change)) error {
	n := len(p.Changes)
	errs, stopped, finished := make([]error, n), make([]bool, n), make([]chan struct{}, n)
	for i := range finished {
		finished[i] = make(chan struct{})
	}
	slots := make(chan struct{}, maxParallel)
	each(n, func(i int) {
		defer close(finished[i])
		for _, before := range p.previous(i) {
			<-finished[before]
			stopped[i] = stopped[i] || stopped[before]
		}
		if stopped[i] {
			return
		}
		slots <- struct{}{}
		defer func() { <-slots }()
		change := p.Changes[i]
		if err := p.apply(change, done); err != nil {
			errs[i] = fmt.Errorf("%s: %w", change.Address, err)
			stopped[i] = true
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
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return p.store.Prune(p.state)
}

// previous returns the changes to wait for before a change. They all come
// before it in the plan, so that no change waits for itself.
func (p *Plan) previous(i int) []int {
	change := p.Changes[i]
	var list []int
	for j, other := range p.Changes[:i] {
		if change.sharesMachine(other) || slices.Contains(change.dependsOn, other.Address) || slices.Contains(other.dependsOn, change.Address) {
			list = append(list, j)
		}
	}
	return list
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

func (p *Plan) apply(change *Change, done func(*Change)) error {
	if err := change.run(); err != nil {
		return err
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if err := p.save(change); err != nil {
		return err
	}
	if change.Action != None {
		done(change)
	}
	return nil
}

// save records a change that was made in the state.
func (p *Plan) save(change *Change) error {
	if change.Desired == nil {
		delete(p.state.Resources, change.Address)
		return p.store.Write(p.state)
	}

	digest, err := p.store.PutContent(change.Desired.Content)
	if err != nil {
		return err
	}
	resource := &state.Resource{
		Type:       change.at.typeName,
		Host:       change.Host,
		Connection: config.ConnectionSSH,
		Address:    change.at.host.Address,
		User:       change.at.host.User,
		Port:       change.at.host.Port,
		Privileged: change.at.privileged,
		Attributes: change.Desired.Attributes,
		DependsOn:  change.dependsOn,
	}
	if change.at.host.Local {
		resource.Connection = config.ConnectionLocal
	}
	if change.Recorded != nil {
		resource.Versions = change.Recorded.Versions
	}
	resource.Record(digest, time.Now())
	if change.Recorded != nil && same(change.Recorded, resource) {
		return nil
	}
	p.state.Resources[change.Address] = resource
	return p.store.Write(p.state)
}

// run changes the machine, unless it is no longer as it was when the plan
// was made: a change that was not shown is never made.
func (c *Change) run() error {
	switch c.Action {
	case Create, Update, Adopt:
		if err := c.unchanged(c.at, c.Desired, c.Actual); err != nil || c.Action == Adopt {
			return err
		}
		return c.at.write(c.Desired)
	case Replace:
		if err := c.unchanged(c.at, c.Desired, c.Actual); err != nil {
			return err
		}
		if c.Previous != nil {
			if err := c.remove(c.before, c.Previous); err != nil {
				return err
			}
		}
		return c.at.write(c.Desired)
	case Delete:
		return c.remove(c.at, c.Actual)
	}
	return nil
}

func (c *Change) remove(from place, object *resource.Object) error {
	if err := c.unchanged(from, object, object); err != nil {
		return err
	}
	return from.remove(object.Attributes[c.kind.Key()])
}

// unchanged checks that the object with the key of another one is still the
// planned one.
func (c *Change) unchanged(at place, identified, planned *resource.Object) error {
	key := identified.Attributes[c.kind.Key()]
	actual, err := at.read(key)
	if err != nil {
		return err
	}
	if !actual.Equal(planned) {
		return fmt.Errorf("%s changed since the plan was made: plan again", key)
	}
	return nil
}

func same(a, b *state.Resource) bool {
	return a.Type == b.Type && a.Host == b.Host && a.Connection == b.Connection &&
		a.Address == b.Address && a.User == b.User && a.Port == b.Port && a.Privileged == b.Privileged &&
		maps.Equal(a.Attributes, b.Attributes) && slices.Equal(a.DependsOn, b.DependsOn) &&
		slices.Equal(a.Versions, b.Versions)
}
