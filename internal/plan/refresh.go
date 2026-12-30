// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Options tell which plan is made of a configuration. A saved plan has them.
type Options struct {
	// RefreshOnly only records in the state what is there.
	RefreshOnly bool `json:"refresh_only,omitempty"`
	// NoRefresh takes what the state has for what is there, instead of reading it.
	NoRefresh bool `json:"no_refresh,omitempty"`
	// Destroy removes all that is managed.
	Destroy bool `json:"destroy,omitempty"`
	// Replace holds the addresses of what is made again although no change needs it.
	Replace []string `json:"replace,omitempty"`
	// Choice tells which hosts count, nil for all.
	Choice *Choice `json:"choice,omitempty"`
	// Wave is the number of machines to change before the next ones, 0 for all together,
	// and MaxFailures how many of them may fail.
	Wave        int   `json:"wave,omitempty"`
	MaxFailures Limit `json:"max_failures,omitzero"`
}

// Recalls tells that the objects of the providers are taken as the state has them, as
// no change of them is planned.
func (o Options) Recalls() bool { return o.RefreshOnly || o.Destroy }

// sameAs tells whether two plans were made for the same thing. The waves can be told later.
func (o Options) sameAs(other Options) bool {
	return o.RefreshOnly == other.RefreshOnly && o.NoRefresh == other.NoRefresh && o.Destroy == other.Destroy && slices.Equal(o.Replace, other.Replace) && o.Choice.String() == other.Choice.String()
}

// Plan makes the plan that the options ask for.
func (o Options) Plan(configuration *config.Config, store *state.Store, connect Connect) (*Plan, hcl.Diagnostics) {
	switch {
	case o.RefreshOnly:
		return refreshed(configuration, store, connect)
	case o.Destroy:
		return Destroy(configuration, store, connect)
	}
	return New(configuration, store, connect)
}

// refreshed plans to record in the state what is there, whatever is declared: what
// changed outside of tofa is then no longer a drift, and the next plan compares it with
// the declaration. The configuration only tells how to reach the hosts and the
// providers, and nothing but the state changes. The outputs stay those of the last
// apply.
func refreshed(configuration *config.Config, store *state.Store, connect Connect) (*Plan, hcl.Diagnostics) {
	return around(configuration, store, connect, scope{}, func(configuration *config.Config, reached *machines) (*Plan, hcl.Diagnostics) {
		return lookAtAll(configuration, store, reached)
	})
}

func lookAtAll(configuration *config.Config, store *state.Store, reached *machines) (*Plan, hcl.Diagnostics) {
	recorded, err := savedState(configuration, store)
	if err != nil {
		return nil, hcl.Diagnostics{failure("Cannot read the state", err, nil)}
	}
	engine := engineOf(configuration)
	plan := &Plan{state: recorded, store: store, machines: reached, configuration: configuration, engine: engine, options: Options{RefreshOnly: true}}
	plan.files = managedFiles(configuration, nil, recorded)
	addresses := slices.DeleteFunc(recorded.Addresses(), engine.leaves)
	plan.Changes = make([]*Change, len(addresses))
	errs := make([]error, len(addresses))
	each(len(addresses), func(i int) {
		if plan.Changes[i], errs[i] = plan.look(addresses[i]); errs[i] != nil && recorded.Resources[addresses[i]] != nil {
			errs[i] = fmt.Errorf("%s: %w", addresses[i], errs[i])
		}
	})
	if err := errors.Join(errs...); err != nil {
		return nil, hcl.Diagnostics{failure("Cannot read what is managed", err, nil)}
	}
	return plan, nil
}

// look compares something that the state has with what is there.
func (p *Plan) look(address string) (*Change, error) {
	if recorded := p.state.Objects[address]; recorded != nil {
		if p.engine == nil {
			return nil, fmt.Errorf("%s belongs to a provider, and nothing runs the providers", address)
		}
		o, err := p.engine.removed(address)
		if err != nil {
			return nil, err
		}
		if o.action == Delete {
			if o.action = None; !o.found.Value.RawEquals(o.last) {
				o.action = Refresh
			}
		}
		return &Change{Address: address, Action: o.action, object: o, onlyRecords: true}, nil
	}
	recorded := p.state.Resources[address]
	kind, ok := resource.Lookup(recorded.Type)
	if !ok {
		return nil, fmt.Errorf("unknown type %q in the state", recorded.Type)
	}
	change := &Change{Address: address, Host: recorded.Host, Action: None, Recorded: recorded, kind: kind, brought: recorded.Brought, onlyRecords: true}
	var err error
	if change.at, err = p.lastPlace(p.configuration, recorded); err != nil {
		return nil, err
	}
	if change.Actual, err = change.at.read(recorded.Attributes[kind.Key()], recorded.Brought); errors.As(err, &change.unanswered) {
		return change, nil
	} else if err != nil {
		return nil, err
	}
	if err := p.drift(change, change.Actual, nil, change.at.matches); err != nil {
		return nil, err
	}
	switch {
	case change.Actual == nil:
		change.Action = Forget
	case change.Drifted:
		change.Action = Refresh
	}
	return change, nil
}

// recordFound records in the state what was found. The content is not kept, only its
// sum: it was never applied.
func (p *Plan) recordFound(change *Change, done func(*Change)) error {
	if change.Action == None {
		return nil
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	switch o := change.object; {
	case change.Action == Forget:
		delete(p.state.Resources, change.Address)
		delete(p.state.Objects, change.Address)
	case o != nil:
		running, err := p.engine.Provider(o.source)
		if err != nil {
			return err
		}
		found, err := o.record(o.found, running.Resources[o.typeName], o.recorded.DependsOn)
		if err != nil {
			return err
		}
		found.Unfinished, found.Tainted, found.Spared = o.recorded.Unfinished, o.recorded.Tainted, o.recorded.Spared
		p.state.Objects[change.Address] = found
	default:
		found := *change.Recorded
		found.Attributes, found.Brought = change.Actual.Attributes, change.Actual.Brought
		found.Versions = slices.Clone(found.Versions)
		if change.Actual.Content != nil && !change.sameContent {
			found.Record(change.Actual.Digest(), time.Now())
		}
		p.state.Resources[change.Address] = &found
	}
	if err := p.store.Write(p.state); err != nil {
		return err
	}
	done(change)
	return nil
}
