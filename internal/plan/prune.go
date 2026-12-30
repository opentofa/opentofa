// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// broughtBy returns what came with the object that a change removes.
func (p *Plan) broughtBy(change *Change) map[string]string {
	if change.Action != Delete && change.Previous == nil || change.inPlace {
		return nil
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	for _, address := range []string{change.Address, change.Former} {
		if recorded := p.state.Resources[address]; recorded != nil {
			return recorded.Brought
		}
	}
	return nil
}

// deletion returns the options to delete the recorded object with. A package that
// another one replaces on its machine is not purged: the new one may use its files.
func (c *Change) deletion() map[string]string {
	if c.Action != Delete && resource.Purges(c.before.typeName, c.Recorded.Options) && c.before.host.Endpoint() == c.at.host.Endpoint() {
		return nil
	}
	return c.Recorded.Options
}

// purges tells whether the change purges a package.
func (c *Change) purges() bool {
	return (c.Action == Delete || c.Previous != nil) && c.Recorded != nil && resource.Purges(c.last().typeName, c.deletion())
}

// prune removes what came with a removed object and that nothing needs any
// more. Another resource of the machine takes charge of the rest, so that it
// is removed one day.
func (p *Plan) prune(change *Change, brought map[string]string) error {
	from := change.at
	if change.Action != Delete {
		from = change.before
	}
	names, heir := p.heirs(change, from, brought)
	if len(names) == 0 {
		return nil
	}
	left, err := from.prune(names, change.deletion())
	if err != nil && left == nil {
		left = brought
	}
	if len(left) == 0 || heir == "" {
		return err
	}
	return errors.Join(err, p.inherit(heir, left))
}

// heirs returns the names that no resource of the machine manages on its own,
// and the address of the resource that takes charge of those that stay.
func (p *Plan) heirs(change *Change, from place, brought map[string]string) (names []string, heir string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	forgotten := map[string]bool{}
	free := maps.Clone(brought)
	for _, other := range p.Changes {
		forgotten[other.Address] = other.Action == Forget && !other.rules.Spared
		if other.rules.Spared && other.Recorded != nil && other.Recorded.Type == from.typeName && lastHost(p.configuration, other.Recorded).Endpoint() == from.host.Endpoint() {
			// It stays, even if the state no longer has it.
			delete(free, other.Recorded.Attributes[change.kind.Key()])
		}
	}
	for _, address := range slices.Sorted(maps.Keys(p.state.Resources)) {
		recorded := p.state.Resources[address]
		if recorded.Type != from.typeName || lastHost(p.configuration, recorded).Endpoint() != from.host.Endpoint() {
			continue
		}
		// It is only forgotten because it came with another one.
		if forgotten[address] && !recorded.Adopted {
			continue
		}
		delete(free, recorded.Attributes[change.kind.Key()])
		// One that was there before is never removed.
		if !recorded.Adopted && (heir == "" || address == change.Address) {
			heir = address
		}
	}
	return slices.Sorted(maps.Keys(free)), heir
}

// inherit adds to a resource of the state what came with another one.
func (p *Plan) inherit(address string, left map[string]string) error {
	p.mutex.Lock()
	recorded := *p.state.Resources[address]
	p.mutex.Unlock()
	all := maps.Clone(left)
	maps.Copy(all, recorded.Brought)
	at, err := p.lastPlace(p.configuration, &recorded)
	if err != nil {
		return err
	}
	found, err := at.read(at.key(&recorded), all)
	if err != nil || found == nil {
		return err
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	digest, err := p.store.PutContent(found.Content)
	if err != nil {
		return err
	}
	recorded.Attributes, recorded.Brought = found.Attributes, found.Brought
	recorded.Versions = slices.Clone(recorded.Versions)
	recorded.Record(digest, time.Now())
	p.state.Resources[address] = &recorded
	return p.store.Write(p.state)
}

// key returns what identifies the object of a resource of the state.
func (p place) key(recorded *state.Resource) string { return keyOf(recorded) }

func keyOf(recorded *state.Resource) string {
	kind, ok := resource.Lookup(recorded.Type)
	if !ok {
		return ""
	}
	return recorded.Attributes[kind.Key()]
}
