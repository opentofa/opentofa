// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/version"
)

// describedFormat is the version of the description of a plan. It only grows when
// what other programs read has another meaning or is gone, not when there is more
// of it.
const describedFormat = 1

// description is a plan for other programs, without what must not be shown.
type description struct {
	Format int `json:"format"`
	// Version is the one of tofa.
	Version string    `json:"tofa_version"`
	MadeAt  time.Time `json:"made_at"`
	// Destroy tells that the plan removes all that is managed.
	Destroy bool                `json:"destroy,omitempty"`
	Changes []changeDescription `json:"changes"`
	// Unchanged holds what is managed, or declared, and stays as it is.
	Unchanged []changeDescription          `json:"unchanged"`
	Outputs   map[string]outputDescription `json:"outputs"`
	// Unreachable holds the machines that could not be reached, and SetAside what stays
	// as it is because of them: the plan is not complete.
	Unreachable []awayDescription  `json:"unreachable,omitempty"`
	SetAside    []asideDescription `json:"set_aside,omitempty"`
	// Choice tells which hosts the plan is about, nil for all, and LeftOut what it leaves.
	Choice  *Choice  `json:"choice,omitempty"`
	LeftOut []string `json:"left_out,omitempty"`
	// Replace holds the addresses of what the command asked to replace.
	Replace []string `json:"replace,omitempty"`
	// Gone holds the hosts that are no longer declared and that the plan leaves without
	// their resources, by block.
	Gone []goneHosts `json:"gone_hosts,omitempty"`
	// Waves tells in which order the machines are changed, nil for all together.
	Waves *wavesDescription `json:"waves,omitempty"`
	// State tells how the apply will keep the state, when this changes.
	State         string                         `json:"state,omitempty"`
	Variables     map[string]variableDescription `json:"variables"`
	Configuration *config.Description            `json:"configuration"`
}

type changeDescription struct {
	Address string `json:"address"`
	Host    string `json:"host,omitempty"`
	Action  Action `json:"action"`
	Former  string `json:"former,omitempty"`
	Drifted bool   `json:"drifted"`
	// Spared tells that the former object is left as it is instead of being deleted.
	Spared bool `json:"spared,omitempty"`
	// Purged tells that a package is deleted with its configuration files.
	Purged bool `json:"purged,omitempty"`
	// Erases tells what is lost, for a disk that is not empty.
	Erases string `json:"erases,omitempty"`
	// Unanswered tells that the apply has to look whether it is done.
	Unanswered bool `json:"unanswered,omitempty"`
	// Restarts tells that the machine restarts to run the system that was made on it, and
	// AfterSystem is the address of the one that the change waits for. MayOverwrite tells that
	// what this system brings is overwritten: the plan cannot know it.
	Restarts     bool   `json:"restarts,omitempty"`
	AfterSystem  string `json:"after_system,omitempty"`
	MayOverwrite bool   `json:"may_overwrite,omitempty"`
	// TriggeredBy holds the changes that trigger an action, or a replacement.
	TriggeredBy []string           `json:"triggered_by,omitempty"`
	Before      *objectDescription `json:"before"`
	After       *objectDescription `json:"after"`
	// Applied is the object as last applied, when it is not the one before.
	Applied *objectDescription `json:"applied,omitempty"`
	// Kind is resource, object or action, and Provider the provider of an object.
	Kind     string `json:"kind"`
	Type     string `json:"type"`
	Provider string `json:"provider,omitempty"`
	// ReplacedFor holds what cannot change without another object, and Unfinished
	// tells that the creation of the object failed.
	ReplacedFor []string `json:"replaced_for,omitempty"`
	Unfinished  bool     `json:"unfinished,omitempty"`
	// ReplaceReason tells why the object is replaced when no change needs it: tainted, or
	// requested by an option.
	ReplaceReason string   `json:"replace_reason,omitempty"`
	DependsOn     []string `json:"depends_on,omitempty"`
}

type objectDescription struct {
	Values map[string]json.RawMessage `json:"values"`
	// SHA256 is the sum of the content.
	SHA256 string `json:"sha256,omitempty"`
	// Sensitive holds the names of the values that are not shown, and Unknown
	// those that are known after the apply.
	Sensitive []string `json:"sensitive,omitempty"`
	Unknown   []string `json:"unknown,omitempty"`
	// Partial holds the values of Unknown that are known in part, with null for the
	// rest, whose paths are in UnknownParts.
	Partial      map[string]json.RawMessage `json:"partial,omitempty"`
	UnknownParts []string                   `json:"unknown_parts,omitempty"`
	// Brought holds the versions of the packages that came with this one.
	Brought map[string]string `json:"brought,omitempty"`
}

type outputDescription struct {
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Sensitive bool            `json:"sensitive"`
	Unknown   bool            `json:"unknown"`
	Action    Action          `json:"action"`
}

type variableDescription struct {
	// Value is absent when it is sensitive, or when the variable has none.
	Value     json.RawMessage `json:"value,omitempty"`
	Sensitive bool            `json:"sensitive"`
}

// date returns when the plan was made. It stays the same.
func (p *Plan) date() time.Time {
	if p.madeAt.IsZero() {
		p.madeAt = time.Now().UTC().Truncate(time.Second)
	}
	return p.madeAt
}

// Describe returns the plan as JSON, without what must not be shown.
func (p *Plan) Describe() ([]byte, error) { return p.describe(p.date()) }

// describe returns the changes of the plan as JSON.
func (p *Plan) describe(madeAt time.Time) ([]byte, error) {
	shown := description{Format: describedFormat, Version: version.Version, MadeAt: madeAt, Destroy: p.options.Destroy, Changes: []changeDescription{}, Unchanged: []changeDescription{}, Outputs: map[string]outputDescription{}}
	shown.Unreachable, shown.SetAside = p.describeAside()
	shown.Choice, shown.LeftOut = p.options.Choice, p.LeftOut()
	shown.Replace = p.options.Replace
	shown.Waves, shown.Gone = p.describeWaves(), p.findGone()
	for _, change := range p.Changes {
		one := changeDescription{Address: change.Address, Host: change.Host, Action: change.Action, Former: change.Former, Drifted: change.Drifted, Spared: change.rules.Spared && (change.Action == Replace || change.Action == Forget), Purged: change.purges(), Erases: change.Actual.Loses(), Unanswered: change.unanswered != nil, Restarts: change.restarts, AfterSystem: change.afterSystem(), MayOverwrite: change.after != nil && change.after.installs && change.object == nil && change.operation == nil, TriggeredBy: slices.Concat(change.causes, change.removals, change.replacedBy), ReplaceReason: change.asked}
		var err error
		if one.Before, one.After, err = change.describe(); err != nil {
			return nil, err
		}
		if o := change.object; o != nil {
			if o.source.RunOn != nil && o.source.RunOn.Host != nil {
				one.Host = o.hostName()
			}
			one.Drifted = o.recorded != nil && !o.found.Value.RawEquals(o.former())
		}
		if err = p.explain(change, &one); err != nil {
			return nil, err
		}
		if change.Action == None && change.unanswered == nil {
			shown.Unchanged = append(shown.Unchanged, one)
			continue
		}
		shown.Changes = append(shown.Changes, one)
	}
	for _, name := range p.changedOutputs() {
		before, after := p.state.Outputs[name], p.outputs[name]
		one := outputDescription{Unknown: p.later[name], Sensitive: before != nil && before.Sensitive || after != nil && after.Sensitive, Action: Update}
		switch {
		case before == nil:
			one.Action = Create
		case after == nil && !one.Unknown:
			one.Action = Delete
		}
		if !one.Sensitive {
			one.Before, one.After = outputValue(before), outputValue(after)
		}
		shown.Outputs[name] = one
	}
	if p.store.Converts() {
		shown.State = "encrypted"
		if p.store.IsInClear() {
			shown.State = "clear"
		}
	}
	var err error
	if shown.Variables, err = describeVariables(p.configuration); err != nil {
		return nil, err
	}
	if shown.Configuration, err = p.configuration.Describe(); err != nil {
		return nil, err
	}
	return json.Marshal(shown)
}

// explain tells what a change is about and why it is made.
func (p *Plan) explain(change *Change, one *changeDescription) (err error) {
	one.Kind, one.Type, one.DependsOn = "resource", p.typeOf(change.Address), change.dependsOn
	var applied *objectDescription
	switch o := change.object; {
	case o != nil:
		one.Kind, one.Type, one.Provider, one.ReplacedFor = "object", o.typeName, o.source.Name, o.causes
		one.ReplaceReason = o.asked
		if o.recorded != nil {
			one.Unfinished = o.recorded.Unfinished
			applied, err = describeValue(o.former(), o.hidden())
		}
	case change.operation != nil:
		one.Kind = "action"
	case change.Recorded != nil:
		if change.Action == Replace {
			one.ReplacedFor = change.replacedFor()
		}
		applied, err = change.describeApplied(one.Before)
	}
	if applied != nil && !reflect.DeepEqual(applied, one.Before) {
		one.Applied = applied
	}
	return err
}

// typeOf returns the type of what has an address, declared or in the state.
func (p *Plan) typeOf(address string) string {
	if declared := p.configuration.Resources[address]; declared != nil {
		return declared.Type
	}
	if declared := p.configuration.Actions[address]; declared != nil {
		return declared.Type
	}
	if recorded := p.state.Resources[address]; recorded != nil {
		return recorded.Type
	}
	if recorded := p.state.Actions[address]; recorded != nil {
		return recorded.Type
	}
	return ""
}

// replacedFor returns the arguments that tell which object is managed and that
// change.
func (c *Change) replacedFor() []string {
	var names []string
	if c.before.host.Endpoint() != c.at.host.Endpoint() {
		names = append(names, "host")
	}
	if key := c.kind.Key(); c.Recorded.Attributes[key] != c.target.key {
		names = append(names, key)
	}
	return names
}

// describeApplied describes a resource as last applied. What is ignored is as it was
// found: its changes are not a drift.
func (c *Change) describeApplied(before *objectDescription) (*objectDescription, error) {
	found, last := c.found(), c.Recorded
	applied := &resource.Object{Attributes: map[string]string{}, Brought: last.Brought}
	for name, value := range last.Attributes {
		if found != nil && (c.keptDrift.Attribute(name) || c.matchedDrift.SameAttribute(name, found.Attributes[name], value)) {
			value = found.Attributes[name]
		}
		applied.Attributes[name] = value
	}
	shown, err := c.describeObject(applied)
	if err != nil {
		return nil, err
	}
	switch {
	case found != nil && (c.sameContent || keptContent(found, last, c.keptDrift)):
		shown.SHA256, shown.Sensitive = before.SHA256, before.Sensitive
	case digest(last) == "":
	case c.isSecret():
		shown.Sensitive = []string{"content"}
	default:
		shown.SHA256 = digest(last)
	}
	if found != nil && sameBrought(found, last, c.keptDrift) {
		shown.Brought = found.Brought
	}
	return shown, nil
}

// found returns the object that a change starts from, nil when there is none.
func (c *Change) found() *resource.Object {
	if c.Previous != nil {
		return c.Previous
	}
	return c.Actual
}

// hidden returns the names of the attributes that are, or were, sensitive.
func (o *object) hidden() []string {
	if o.recorded == nil {
		return o.sensitive
	}
	return union(o.sensitive, o.recorded.Sensitive)
}

// describeVariables describes the variables with their values.
func describeVariables(configuration *config.Config) (map[string]variableDescription, error) {
	all := map[string]variableDescription{}
	for name, variable := range configuration.Variables {
		one, value := variableDescription{Sensitive: variable.Sensitive}, variable.Input
		if value == cty.NilVal {
			value = variable.Default
		}
		if !one.Sensitive && value != cty.NilVal && value.IsWhollyKnown() {
			var err error
			if one.Value, err = ctyjson.Marshal(value, value.Type()); err != nil {
				return nil, err
			}
		}
		all[name] = one
	}
	return all, nil
}

func outputValue(output *state.Output) json.RawMessage {
	if output == nil {
		return nil
	}
	return output.Value
}

func (c *Change) describe() (before, after *objectDescription, err error) {
	if o := c.object; o != nil {
		hidden := o.hidden()
		if before, err = describeValue(o.found.Value, hidden); err != nil {
			return nil, nil, err
		}
		desired := o.declared
		if o.planned != nil {
			desired = o.planned.Value
		}
		after, err = describeValue(desired, hidden)
		return before, after, err
	}
	if before, err = c.describeObject(c.found()); err != nil {
		return nil, nil, err
	}
	if c.Desired == nil && c.deferred != nil {
		after, err = describeValue(cty.ObjectVal(c.declaredValues()), nil)
	} else {
		after, err = c.describeObject(c.Desired)
	}
	return before, after, err
}

func (c *Change) describeObject(object *resource.Object) (*objectDescription, error) {
	if object == nil {
		return nil, nil
	}
	shown := &objectDescription{Values: map[string]json.RawMessage{}, Brought: object.Brought}
	for _, values := range []map[string]string{object.Options, object.Attributes} {
		for name, value := range values {
			text, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			shown.Values[name] = text
		}
	}
	switch {
	case object.Content == nil:
	case c.isSecret():
		shown.Sensitive = []string{"content"}
	default:
		shown.SHA256 = object.Digest()
	}
	return shown, nil
}

// describeValue describes a value that is an object, nil when it is null.
func describeValue(value cty.Value, hidden []string) (*objectDescription, error) {
	if value == cty.NilVal || value.IsNull() || !value.IsKnown() {
		return nil, nil
	}
	shown := &objectDescription{Values: map[string]json.RawMessage{}}
	for name, one := range value.AsValueMap() {
		switch {
		case config.IsSensitive(one) || slices.Contains(hidden, name):
			shown.Sensitive = append(shown.Sensitive, name)
		case !one.IsWhollyKnown():
			shown.Unknown = append(shown.Unknown, name)
			if !one.IsKnown() {
				continue
			}
			text, err := knownParts(one, cty.GetAttrPath(name), &shown.UnknownParts)
			if err != nil {
				return nil, err
			}
			if shown.Partial == nil {
				shown.Partial = map[string]json.RawMessage{}
			}
			shown.Partial[name] = text
		default:
			text, err := ctyjson.Marshal(one, one.Type())
			if err != nil {
				return nil, err
			}
			shown.Values[name] = text
		}
	}
	slices.Sort(shown.Sensitive)
	slices.Sort(shown.Unknown)
	slices.Sort(shown.UnknownParts)
	return shown, nil
}

// knownParts returns a value with null for what is not known, whose paths it adds to
// the list.
func knownParts(value cty.Value, path cty.Path, unknown *[]string) (json.RawMessage, error) {
	ty := value.Type()
	switch {
	case !value.IsKnown():
		*unknown = append(*unknown, provider.PathText(path))
		return json.RawMessage("null"), nil
	case value.IsWhollyKnown():
		return ctyjson.Marshal(value, ty)
	case ty.IsObjectType() || ty.IsMapType():
		parts := map[string]json.RawMessage{}
		for name, one := range value.AsValueMap() {
			next := path.GetAttr(name)
			if ty.IsMapType() {
				next = path.IndexString(name)
			}
			var err error
			if parts[name], err = knownParts(one, next, unknown); err != nil {
				return nil, err
			}
		}
		return json.Marshal(parts)
	}
	var parts []json.RawMessage
	for i, one := range value.AsValueSlice() {
		text, err := knownParts(one, path.IndexInt(i), unknown)
		if err != nil {
			return nil, err
		}
		parts = append(parts, text)
	}
	return json.Marshal(parts)
}
