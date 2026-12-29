// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// description is a plan for other programs, without what must not be shown.
type description struct {
	Format  int                          `json:"format"`
	MadeAt  time.Time                    `json:"made_at"`
	Changes []changeDescription          `json:"changes"`
	Outputs map[string]outputDescription `json:"outputs"`
	// State tells how the apply will keep the state, when this changes.
	State string `json:"state,omitempty"`
}

type changeDescription struct {
	Address string `json:"address"`
	Host    string `json:"host,omitempty"`
	Action  Action `json:"action"`
	Former  string `json:"former,omitempty"`
	Drifted bool   `json:"drifted"`
	// Unanswered tells that the apply has to look whether it is done.
	Unanswered bool `json:"unanswered,omitempty"`
	// TriggeredBy holds the changes that trigger an action.
	TriggeredBy []string           `json:"triggered_by,omitempty"`
	Before      *objectDescription `json:"before"`
	After       *objectDescription `json:"after"`
}

type objectDescription struct {
	Values map[string]json.RawMessage `json:"values"`
	// SHA256 is the sum of the content.
	SHA256 string `json:"sha256,omitempty"`
	// Sensitive holds the names of the values that are not shown, and Unknown
	// those that are known after the apply.
	Sensitive []string `json:"sensitive,omitempty"`
	Unknown   []string `json:"unknown,omitempty"`
}

type outputDescription struct {
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Sensitive bool            `json:"sensitive"`
	Unknown   bool            `json:"unknown"`
}

// describe returns the changes of the plan as JSON.
func (p *Plan) describe(madeAt time.Time) ([]byte, error) {
	shown := description{Format: savedFormat, MadeAt: madeAt, Changes: []changeDescription{}, Outputs: map[string]outputDescription{}}
	for _, change := range p.Changes {
		if change.Action == None && change.unanswered == nil {
			continue
		}
		one := changeDescription{Address: change.Address, Host: change.Host, Action: change.Action, Former: change.Former, Drifted: change.Drifted, Unanswered: change.unanswered != nil, TriggeredBy: slices.Concat(change.causes, change.removals)}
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
		shown.Changes = append(shown.Changes, one)
	}
	for _, name := range p.changedOutputs() {
		before, after := p.state.Outputs[name], p.outputs[name]
		one := outputDescription{Unknown: p.later[name], Sensitive: before != nil && before.Sensitive || after != nil && after.Sensitive}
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
	return json.Marshal(shown)
}

func outputValue(output *state.Output) json.RawMessage {
	if output == nil {
		return nil
	}
	return output.Value
}

func (c *Change) describe() (before, after *objectDescription, err error) {
	if o := c.object; o != nil {
		var hidden []string
		hidden = append(hidden, o.sensitive...)
		if o.recorded != nil {
			hidden = append(hidden, o.recorded.Sensitive...)
		}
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
	found := c.Actual
	if c.Previous != nil {
		found = c.Previous
	}
	if before, err = c.describeObject(found); err != nil {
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
	shown := &objectDescription{Values: map[string]json.RawMessage{}}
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
	case c.hidden():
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
	return shown, nil
}
