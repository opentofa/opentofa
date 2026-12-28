// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Apply makes the changes, in order, and calls done after each one. The
// state is saved after each change: when one fails, it holds those already
// made. The store must be locked since before the plan was made.
func (p *Plan) Apply(done func(*Change)) error {
	for _, change := range p.Changes {
		if err := p.apply(change); err != nil {
			return fmt.Errorf("%s: %w", change.Address, err)
		}
		if change.Action != None {
			done(change)
		}
	}
	return p.store.Prune(p.state)
}

func (p *Plan) apply(change *Change) error {
	if err := change.run(); err != nil {
		return err
	}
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
