// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package plan compares the configuration, the state and the machines, and
// applies the difference.
package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/graph"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// Action is what a change does.
type Action string

// The actions.
const (
	// None leaves a resource that is already as declared.
	None Action = "no change"
	// Create makes an object that is absent.
	Create Action = "create"
	// Update changes an object in place.
	Update Action = "update"
	// Replace deletes an object and makes another one elsewhere.
	Replace Action = "replace"
	// Delete removes an object that is no longer declared.
	Delete Action = "delete"
	// Adopt starts to manage an object that is already as declared.
	Adopt Action = "adopt"
	// Forget stops managing an object without touching the machine.
	Forget Action = "forget"
)

// Change is what happens to a resource.
type Change struct {
	Address string
	Host    string
	Action  Action
	// Recorded is the resource in the state, nil when it is not managed yet.
	Recorded *state.Resource
	// Drifted tells whether the object changed since it was last applied.
	Drifted bool
	// Applied is the content last applied, nil when it is not kept.
	Applied []byte
	// Actual is the object found on the machine, nil when it is absent.
	Actual *resource.Object
	// Previous is the object that a replacement deletes, nil when it is
	// already absent.
	Previous *resource.Object
	// Desired is the declared object, nil when nothing is declared.
	Desired *resource.Object

	kind resource.Type
	// at is where the object is declared, or last was when it no longer is;
	// before is where the object to replace is.
	at, before place
	dependsOn  []string
}

// Plan is a list of changes, in the order they are applied.
type Plan struct {
	Changes []*Change

	state    *state.State
	store    *state.Store
	machines machines
}

// Close ends the connections to the machines.
func (p *Plan) Close() error { return p.machines.close() }

// Empty tells whether the plan has nothing to do.
func (p *Plan) Empty() bool {
	return !slices.ContainsFunc(p.Changes, func(c *Change) bool { return c.Action != None })
}

// New compares the configuration, the state and the machines. It changes
// nothing. The plan keeps the connections to the machines until it is closed.
func New(configuration *config.Config, store *state.Store, connect Connect) (_ *Plan, diags hcl.Diagnostics) {
	declared, diags := targets(configuration)
	if diags.HasErrors() {
		return nil, diags
	}
	for _, t := range declared {
		diags = append(diags, ready(t)...)
	}
	if diags.HasErrors() {
		return nil, diags
	}
	recorded, err := store.Read()
	if err != nil {
		return nil, append(diags, failure("Cannot read the state", err, nil))
	}

	plan := &Plan{state: recorded, store: store, machines: machines{connect: connect, open: map[string]transport.Machine{}}}
	defer func() {
		if diags.HasErrors() {
			_ = plan.Close()
		}
	}()
	diags = append(diags, plan.reachAll(configuration, declared)...)
	if diags.HasErrors() {
		return nil, diags
	}
	claimed := map[string]bool{}
	for _, t := range declared {
		claimed[claim(t.host.Endpoint(), t.declared.Type, t.object.Attributes[t.kind.Key()])] = true
	}
	for _, t := range declared {
		change, err := plan.compare(configuration, t, claimed)
		if err != nil {
			diags = append(diags, failure("Cannot read "+t.declared.Address(), err, t.declared.Range.Ptr()))
			continue
		}
		plan.Changes = append(plan.Changes, change)
	}
	removed, err := plan.removals(configuration, claimed)
	if err != nil {
		diags = append(diags, failure("Cannot plan the removals", err, nil))
	}
	plan.Changes = append(plan.Changes, removed...)
	if diags.HasErrors() {
		return nil, diags
	}
	return plan, diags
}

// ready checks that a resource can be planned.
func ready(t target) hcl.Diagnostics {
	if t.known {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Unknown value",
		Detail:   t.declared.Address() + " depends on a variable that has no value. Give one with -var, or a default.",
		Subject:  t.declared.Range.Ptr(),
	}}
}

// reachAll connects to the hosts of the declared resources, and reports each
// one that cannot be reached once.
func (p *Plan) reachAll(configuration *config.Config, declared []target) hcl.Diagnostics {
	var diags hcl.Diagnostics
	tried := map[string]bool{}
	for _, t := range declared {
		if tried[t.host.Endpoint()] {
			continue
		}
		tried[t.host.Endpoint()] = true
		if _, err := p.machines.get(t.host); err != nil {
			host := configuration.Hosts[t.declared.HostName]
			diags = append(diags, failure("Unreachable host", err, host.Range.Ptr()))
		}
	}
	return diags
}

// compare returns the change of a declared resource.
func (p *Plan) compare(configuration *config.Config, t target, claimed map[string]bool) (*Change, error) {
	key := t.object.Attributes[t.kind.Key()]
	machine, err := p.machines.get(t.host)
	if err != nil {
		return nil, err
	}
	at := place{host: t.host, machine: machine, typeName: t.declared.Type, privileged: t.declared.Privileged.True()}
	actual, err := at.read(key)
	if err != nil {
		return nil, err
	}
	change := &Change{
		Address:   t.declared.Address(),
		Host:      t.declared.HostName,
		Recorded:  p.state.Resources[t.declared.Address()],
		Actual:    actual,
		Desired:   t.object,
		kind:      t.kind,
		at:        at,
		dependsOn: t.declared.Dependencies,
	}
	equal := actual.Equal(t.object)
	if change.Recorded == nil {
		switch {
		case actual == nil:
			change.Action = Create
		case equal:
			change.Action = Adopt
		default:
			change.Action = Update
		}
		return change, nil
	}

	if change.before, err = p.lastPlace(configuration, change.Recorded); err != nil {
		return nil, err
	}
	last := change.before.host.Endpoint()
	if oldKey := change.Recorded.Attributes[t.kind.Key()]; oldKey != key || last != t.host.Endpoint() {
		change.Action = Replace
		// The old object stays when another resource now manages it.
		if claimed[claim(last, t.declared.Type, oldKey)] {
			return change, nil
		}
		if change.Previous, err = change.before.read(oldKey); err != nil {
			return nil, err
		}
		return change, p.drift(change, change.Previous)
	}
	switch {
	case actual == nil:
		change.Action = Create
	case equal:
		change.Action = None
	default:
		change.Action = Update
	}
	return change, p.drift(change, actual)
}

// removals returns the changes of the resources that are no longer
// declared, each one before those it depends on.
func (p *Plan) removals(configuration *config.Config, claimed map[string]bool) ([]*Change, error) {
	order := graph.New()
	for address, recorded := range p.state.Resources {
		if _, ok := configuration.Resources[address]; !ok {
			order.Add(address, recorded.DependsOn...)
		}
	}
	addresses, err := order.Order()
	if err != nil {
		return nil, err
	}
	slices.Reverse(addresses)

	var changes []*Change
	for _, address := range addresses {
		recorded := p.state.Resources[address]
		if _, ok := configuration.Resources[address]; ok || recorded == nil {
			continue
		}
		kind, ok := resource.Lookup(recorded.Type)
		if !ok {
			return nil, fmt.Errorf("%s has the unknown type %q in the state", address, recorded.Type)
		}
		change := &Change{
			Address:  address,
			Host:     recorded.Host,
			Action:   Forget,
			Recorded: recorded,
			kind:     kind,
		}
		if change.at, err = p.lastPlace(configuration, recorded); err != nil {
			return nil, err
		}
		key := recorded.Attributes[kind.Key()]
		if !claimed[claim(change.at.host.Endpoint(), recorded.Type, key)] {
			if change.Actual, err = change.at.read(key); err != nil {
				return nil, err
			}
			if change.Actual != nil {
				change.Action = Delete
				if err := p.drift(change, change.Actual); err != nil {
					return nil, err
				}
			}
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// drift compares an object with what was last applied.
func (p *Plan) drift(change *Change, actual *resource.Object) error {
	applied := change.Recorded
	change.Drifted = actual == nil || !maps.Equal(actual.Attributes, applied.Attributes) || actual.Digest() != digest(applied)
	content, err := p.store.Content(digest(applied))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	change.Applied = content
	return nil
}

// digest returns the sum of the content last applied.
func digest(recorded *state.Resource) string {
	if len(recorded.Versions) == 0 {
		return ""
	}
	return recorded.Versions[0].SHA256
}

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

func failure(summary string, err error, subject *hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: summary, Detail: strings.TrimSuffix(err.Error(), ".") + ".", Subject: subject}
}
