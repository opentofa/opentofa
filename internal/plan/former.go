// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/graph"
	"github.com/opentofa/opentofa/internal/state"
)

// A replacement with create_before_destroy makes the new object first. The former one is
// deleted by a change of its own, once all that depends on the resource is changed. The
// state has it until then, under an address that nothing can declare: a later plan
// deletes it like what is no longer declared.
const formerMark = " (former object"

// formerOf returns the address of the resource that had a former object, empty for any
// other address.
func formerOf(address string) string {
	if !strings.HasSuffix(address, ")") {
		return ""
	}
	if at := strings.LastIndex(address, formerMark); at >= 0 {
		return address[:at]
	}
	return ""
}

// formerAddress returns a free address for the former object of a resource.
func (p *Plan) formerAddress(address string) string {
	name := address + formerMark + ")"
	for i := 2; p.state.Resources[name] != nil || p.state.Objects[name] != nil; i++ {
		name = fmt.Sprintf("%s%s %d)", address, formerMark, i)
	}
	return name
}

// createdFirst returns the resources whose new object is made first, with the one that
// asks for it: what they depend on must do the same, or it would be deleted while the
// former object still needs it.
func createdFirst(configuration *config.Config) map[string]string {
	first := map[string]string{}
	// Those that depend on a resource come after it.
	for _, address := range slices.Backward(configuration.Order) {
		declared := configuration.Resources[address]
		if declared.Rules.CreateFirst {
			first[address] = address
		}
		if cause := first[address]; cause != "" {
			for _, needed := range declared.Dependencies {
				if first[needed] == "" {
					first[needed] = cause
				}
			}
		}
	}
	return first
}

// separateFormer gives a change of its own to each former object that is deleted after
// the new one is made.
func (p *Plan) separateFormer(configuration *config.Config) (map[string]*Change, hcl.Diagnostics) {
	formers := map[string]*Change{}
	var diags hcl.Diagnostics
	causes := createdFirst(configuration)
	for _, change := range p.Changes {
		cause := causes[change.Address]
		if cause == "" || change.rules.Spared {
			continue
		}
		former := &Change{Address: p.formerAddress(change.Address), Action: Delete, former: change.Address}
		switch {
		case change.object != nil:
			if change.object.action != Replace {
				continue
			}
			o := *change.object
			o.action, o.declared, o.planned, o.causes, o.asked = Delete, cty.NullVal(o.declared.Type()), nil, nil, ""
			o.recorded, o.sensitive = formerObject(o.recorded), o.recorded.Sensitive
			former.object, former.dependsOn = &o, o.recorded.DependsOn
		case change.inPlace || change.Recorded == nil || !removable(change.kind, change.Recorded):
			continue
		case change.Previous == nil && (change.deferred == nil || change.deferred.placed):
			continue
		default:
			former.Host, former.kind, former.dependsOn = change.Recorded.Host, change.kind, change.Recorded.DependsOn
			former.Recorded, former.at = formerResource(change.Recorded), change.before
			// By then, the new package is there and may use the same files.
			former.Recorded.Options = change.deletion()
			if err := former.take(change); err != nil {
				diags = append(diags, failure("Cannot create the new object first", err, configuration.Resources[change.Address].Range.Ptr()))
			}
		}
		change.formerChange, change.firstFor = former, cause
		formers[former.Address] = former
	}
	// They also need the former objects of what they depended on.
	for _, former := range formers {
		former.setDependencies(union(former.dependsOn, formersAmong(former.dependsOn, slices.Collect(maps.Keys(formers)))))
	}
	p.keepFormers(formers)
	return formers, diags
}

// keepFormers leaves for a later plan the former objects that something set aside still
// needs, and those that these ones need.
func (p *Plan) keepFormers(formers map[string]*Change) {
	for before := -1; before != len(formers); {
		before = len(formers)
		for _, address := range slices.Sorted(maps.Keys(formers)) {
			former := formers[address]
			for needer, dependsOn := range managed(p.state) {
				if slices.Contains(dependsOn, former.former) && p.engine.leaves(needer) && (former.keptFor == "" || needer < former.keptFor) {
					former.keptFor = needer
				}
			}
			for _, one := range p.aside {
				if other := p.formerChangeOf(one.Address); former.keptFor == "" && other != nil && slices.Contains(other.dependsOn, address) {
					former.keptFor = one.Address
				}
			}
			if former.keptFor != "" {
				delete(formers, address)
				if p.engine.leaveWith(address, former.keptFor, former.Host) {
					former.keptAs = "left out"
					continue
				}
				former.keptAs = "set aside"
				p.aside = append(p.aside, Aside{Address: address, Host: former.Host, Endpoint: p.engine.endpointOf(former.keptFor, p.aside), Reason: former.keptFor + ", which needs it, is set aside"})
			}
		}
	}
}

func (p *Plan) formerChangeOf(address string) *Change {
	for _, change := range p.Changes {
		if change.formerChange != nil && change.formerChange.Address == address {
			return change.formerChange
		}
	}
	return nil
}

func (c *Change) setDependencies(list []string) {
	c.dependsOn = list
	if c.object != nil {
		c.object.recorded.DependsOn = list
	} else {
		c.Recorded.DependsOn = list
	}
}

// formersAmong returns the former objects of some resources.
func formersAmong(addresses, formers []string) []string {
	return slices.DeleteFunc(slices.Clone(formers), func(former string) bool { return !slices.Contains(addresses, formerOf(former)) })
}

func formerObject(recorded *state.Object) *state.Object {
	former := *recorded
	former.Spared, former.Tainted = false, false
	return &former
}

func formerResource(recorded *state.Resource) *state.Resource {
	former := *recorded
	former.Spared, former.Tainted = false, false
	return &former
}

// take moves the object to delete from the change that replaces it.
func (c *Change) take(from *Change) error {
	found := from.Previous
	if found == nil {
		return nil
	}
	old, now := found.Attributes[c.kind.Key()], from.target.key
	if c.at.host.Endpoint() == from.at.host.Endpoint() && strings.HasPrefix(now, strings.TrimSuffix(old, "/")+"/") {
		return fmt.Errorf("%s is inside %s, which is deleted after it is made: remove create_before_destroy, or choose another place", now, old)
	}
	c.Actual, c.brought = found, from.Recorded.Brought
	c.Drifted, c.Applied, c.matchedDrift, c.sameContent = from.Drifted, from.Applied, from.matchedDrift, from.sameContent
	from.Previous, from.Drifted, from.Applied = nil, false, nil
	return nil
}

// orderRemovals returns the addresses to remove, each one before those it depends on. The
// former object of a resource goes after the resource and what depends on it.
func orderRemovals(dependencies map[string][]string) ([]string, error) {
	formers := slices.DeleteFunc(slices.Sorted(maps.Keys(dependencies)), func(address string) bool { return formerOf(address) == "" })
	order := func(withFormers bool) ([]string, error) {
		all := graph.New()
		for address, dependsOn := range dependencies {
			all.Add(address, dependsOn...)
			if base := formerOf(address); withFormers && base == "" {
				all.Add(address, formersAmong(append([]string{address}, dependsOn...), formers)...)
			}
		}
		addresses, err := all.Order()
		slices.Reverse(addresses)
		return addresses, err
	}
	addresses, err := order(true)
	if err != nil && len(formers) > 0 {
		// Something that the former object needed now depends on the resource.
		return order(false)
	}
	return addresses, err
}

// delayFormers puts the removals of the former objects at the end, after the actions,
// with the removals of what they need and the actions that these trigger.
func (p *Plan) delayFormers() {
	delayed := map[*Change]bool{}
	for {
		before := len(delayed)
		for _, change := range p.Changes {
			if delayed[change] {
				continue
			}
			delayed[change] = change.former != "" || slices.ContainsFunc(p.Changes, func(other *Change) bool {
				if !delayed[other] {
					return false
				}
				removal := change.operation == nil && p.configuration.Resources[change.Address] == nil
				return removal && slices.Contains(other.dependsOn, change.Address) || slices.Contains(change.removals, other.Address)
			})
			if !delayed[change] {
				delete(delayed, change)
			}
		}
		if len(delayed) == before {
			break
		}
	}
	var first, last []*Change
	for _, change := range p.Changes {
		if delayed[change] {
			last = append(last, change)
		} else {
			first = append(first, change)
		}
	}
	p.Changes = slices.Concat(first, last)
}

// followsNew tells whether the removal of a former object waits for a change: the one of
// its resource, or of what depends on it.
func (c *Change) followsNew(other *Change) bool {
	return c.former != "" && (other.Address == c.former || slices.Contains(other.dependsOn, c.former) ||
		other.operation != nil && slices.Contains(other.operation.Triggers, c.former))
}

// keepFormer puts in the state the former object of a change that has just made a new
// one. The caller holds the state.
func (p *Plan) keepFormer(change *Change) {
	former := change.formerChange
	switch {
	case former == nil:
	case former.object != nil:
		p.state.Objects[former.Address] = former.object.recorded
	case former.Actual != nil:
		p.state.Resources[former.Address] = former.Recorded
	}
}

// goneAlready leaves a former object that is not there to delete: the change that was to
// replace it did something else.
func (p *Plan) goneAlready(change *Change) bool {
	if change.former == "" {
		return false
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if p.state.Resources[change.Address] != nil || p.state.Objects[change.Address] != nil {
		return false
	}
	change.Action = None
	return true
}

// checkCreateFirst refuses create_before_destroy where both objects would be the same one.
func checkCreateFirst(t target) hcl.Diagnostics {
	if !t.declared.Rules.CreateFirst || len(t.declared.ReplaceTriggers) == 0 {
		return nil
	}
	return hcl.Diagnostics{invalidTrigger(errors.New("the new object is made where the former one is, once it is deleted: this resource cannot also have create_before_destroy"), t.declared.ReplaceTriggers[0])}
}

// showFirst tells that the new object is made first.
func (c *Change) showFirst() string {
	text := "the new one is made first, then " + c.formerChange.Address + " is deleted"
	if kept := c.formerChange.keptFor; kept != "" {
		text = "the new one is made first, and " + c.formerChange.Address + " stays for a later plan, as " + kept + " is " + c.formerChange.keptAs
	}
	if c.firstFor != c.Address {
		text += ", as create_before_destroy of " + c.firstFor + " needs"
	}
	return text
}
