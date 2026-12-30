// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// checkTriggers checks what replace_triggered_by names in the resources of the machines,
// and that they can be replaced.
func checkTriggers(configuration *config.Config, t target) hcl.Diagnostics {
	if len(t.declared.ReplaceTriggers) == 0 {
		return nil
	}
	diags := engineOf(configuration).checkTriggers(t.declared)
	problem := ""
	switch {
	case t.declared.Rules.Spared:
		problem = "It would be deleted and made again in the same place: destroy = false cannot leave it there."
	case !t.kind.Removable(false):
		problem = fmt.Sprintf("Nothing deletes a %s: it cannot be replaced.", t.declared.Type)
	default:
		return diags
	}
	return append(diags, invalidTrigger(errors.New(problem), t.declared.ReplaceTriggers[0]))
}

// What asks to replace an object when no change needs it.
const askedByTaint = "tainted"

var errIrreplaceable = errors.New("its object was there before it was managed, or nothing tells how to undo it: it cannot be deleted to be made again")

// CanReplace tells whether the object of a machine can be deleted and made again.
func CanReplace(recorded *state.Resource) error {
	kind, ok := resource.Lookup(recorded.Type)
	if !ok {
		return fmt.Errorf("unknown type %q", recorded.Type)
	}
	if !removable(kind, recorded) {
		return errIrreplaceable
	}
	return nil
}

// withdrawal tells how to no longer ask for a replacement.
func (c *Change) withdrawal() string {
	switch c.asked {
	case askedByTaint:
		return ". To keep it: tofa untaint " + c.Address
	case askedByOption:
		return ". To keep it: no -replace=" + c.Address
	}
	return ""
}

// why tells what a replacement is made for. Without any cause, it is asked for.
func why(asked string, causes []string, separator string) string {
	switch {
	case len(causes) > 0:
	case asked == askedByOption:
		return "as -replace asks"
	default:
		return "as it is tainted"
	}
	return "for the change of" + separator + strings.Join(causes, ", ")
}

func invalidTrigger(err error, trigger config.Trigger) *hcl.Diagnostic {
	return failure("Invalid replace_triggered_by", err, trigger.Range.Ptr())
}

// checkTriggers checks the arguments that replace_triggered_by names.
func (e *Engine) checkTriggers(declared *config.Resource) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, trigger := range declared.ReplaceTriggers {
		if len(trigger.Attribute) == 0 || len(trigger.Resources) == 0 {
			continue
		}
		var err error
		if one := trigger.Resources[0]; one.Provider != nil {
			_, err = e.pathOf(one, trigger.Attribute)
		} else {
			_, err = argumentOf(one, trigger.Attribute)
		}
		if err != nil {
			diags = append(diags, invalidTrigger(err, trigger))
		}
	}
	return diags
}

// pathOf returns the path of a part of an object of a provider.
func (e *Engine) pathOf(declared *config.Resource, attribute hcl.Traversal) (cty.Path, error) {
	running, err := e.Provider(declared.Provider)
	if err != nil {
		return nil, err
	}
	schema := running.Resources[declared.Type]
	path, _, err := schema.Path(attribute)
	return path, err
}

// argumentOf returns the name of an argument of a resource of a machine.
func argumentOf(declared *config.Resource, attribute hcl.Traversal) (string, error) {
	kind, ok := resource.Lookup(declared.Type)
	if !ok {
		// It is reported where it is declared.
		return "", nil
	}
	name, ok := attribute[0].(hcl.TraverseAttr)
	if !ok || len(attribute) > 1 {
		return "", fmt.Errorf("only a whole argument of %s can be named", declared.Address())
	}
	if _, ok := kind.Arguments()[name.Name]; !ok {
		return "", fmt.Errorf("a resource %q has no argument %q. The arguments are: %s", declared.Type, name.Name, names(kind.Arguments()))
	}
	return name.Name, nil
}

// replacedBy returns the objects of the providers whose change replaces a declared one.
// The caller holds the values.
func (e *Engine) replacedBy(declared *config.Resource) []string {
	var causes []string
	for _, trigger := range declared.ReplaceTriggers {
		for _, one := range trigger.Resources {
			if one.Provider == nil {
				continue
			}
			var path cty.Path
			if len(trigger.Attribute) > 0 {
				// It was checked before.
				path, _ = e.pathOf(one, trigger.Attribute)
			}
			if o := e.objects[one.Address()]; o != nil && o.triggers(path) {
				causes = append(causes, one.Address()+textOf(path))
			}
		}
	}
	return causes
}

func textOf(path cty.Path) string {
	if len(path) == 0 {
		return ""
	}
	return "." + provider.PathText(path)
}

// triggers tells whether the change of an object also replaces those that name it, or
// that name a part of it. A value that is not known yet is another one.
func (o *object) triggers(path cty.Path) bool {
	switch o.action {
	case Create, Replace:
		return true
	case Update:
		return len(path) == 0 || changes(path, o.found.Value, o.planned.Value)
	}
	return false
}

// replaceTriggered replaces the objects of the machines that replace_triggered_by asks
// for. The changes are in the order of the dependencies.
func (p *Plan) replaceTriggered(configuration *config.Config) hcl.Diagnostics {
	byAddress := map[string]*Change{}
	for _, change := range p.Changes {
		byAddress[change.Address] = change
	}
	var diags hcl.Diagnostics
	for _, change := range p.Changes {
		declared := configuration.Resources[change.Address]
		if change.object != nil || change.Recorded == nil {
			continue
		}
		if change.Recorded.Tainted {
			change.asked = askedByTaint
		} else if p.engine.replaces(change.Address) {
			change.asked = askedByOption
		}
		if len(declared.ReplaceTriggers) == 0 && change.asked == "" {
			continue
		}
		p.engine.locked(func() { change.replacedBy = p.engine.replacedBy(declared) })
		for _, trigger := range declared.ReplaceTriggers {
			for _, one := range trigger.Resources {
				if cause := byAddress[one.Address()]; cause != nil && cause.object == nil && cause.replaces(trigger.Attribute) {
					text := cause.Address
					if len(trigger.Attribute) > 0 {
						text += "." + trigger.Attribute[0].(hcl.TraverseAttr).Name
					}
					change.replacedBy = append(change.replacedBy, text)
				}
			}
		}
		if err := change.replaceInPlace(); err != nil {
			diags = append(diags, failure("Cannot replace "+change.Address, err, declared.Range.Ptr()))
		}
	}
	return diags
}

// awaitReplacements finds what is set aside and that a change of the plan asks to replace.
func (p *Plan) awaitReplacements(configuration *config.Config) {
	for _, address := range configuration.Order {
		declared := configuration.Resources[address]
		if len(declared.ReplaceTriggers) == 0 || !p.engine.leaves(address) || p.state.Resources[address] == nil && p.state.Objects[address] == nil {
			continue
		}
		for _, trigger := range declared.ReplaceTriggers {
			for _, one := range trigger.Resources {
				i := slices.IndexFunc(p.Changes, func(change *Change) bool { return change.Address == one.Address() })
				if i < 0 || !p.replacesFor(p.Changes[i], one, trigger.Attribute) {
					continue
				}
				if p.replaced == nil {
					p.replaced = map[string][]string{}
				}
				p.replaced[one.Address()] = append(p.replaced[one.Address()], address)
			}
		}
	}
}

func (p *Plan) replacesFor(change *Change, declared *config.Resource, attribute hcl.Traversal) bool {
	if change.object == nil {
		return change.replaces(attribute)
	}
	var path cty.Path
	if len(attribute) > 0 {
		// It was checked before.
		path, _ = p.engine.pathOf(declared, attribute)
	}
	return change.object.triggers(path)
}

// taintAside keeps in the state that what is set aside is to be replaced, for a change that
// was made: a later plan would no longer see it. The caller holds the state.
func (p *Plan) taintAside(cause string) (added bool) {
	for _, address := range p.replaced[cause] {
		if one := p.state.Resources[address]; one != nil && !one.Tainted {
			tainted := *one
			tainted.Tainted, added = true, true
			p.state.Resources[address] = &tainted
		}
		if one := p.state.Objects[address]; one != nil && !one.Tainted {
			tainted := *one
			tainted.Tainted, added = true, true
			p.state.Objects[address] = &tainted
		}
	}
	return added
}

// locked calls a function while nothing changes the objects.
func (e *Engine) locked(f func()) {
	if e == nil {
		return
	}
	e.values.Lock()
	defer e.values.Unlock()
	f()
}

// replaces tells whether a change on a machine also replaces the objects that name its
// resource, or one of its arguments.
func (c *Change) replaces(attribute hcl.Traversal) bool {
	if c.Action != Update || len(attribute) == 0 || c.Desired == nil || c.Actual == nil {
		return c.triggers()
	}
	name := attribute[0].(hcl.TraverseAttr).Name
	argument := c.kind.Arguments()[name]
	switch {
	case argument.Content:
		return !bytes.Equal(c.Actual.Content, c.Desired.Content)
	case argument.Option:
		return c.Recorded == nil || c.Recorded.Options[name] != c.Desired.Options[name]
	}
	return slices.ContainsFunc(resource.AttributesOf(c.kind, name), func(one string) bool { return c.Actual.Attributes[one] != c.Desired.Attributes[one] })
}

// replaceInPlace makes a change delete the object, then make it again as it is declared,
// if something asks for it and there is an object that stays in its place.
func (c *Change) replaceInPlace() error {
	if len(c.replacedBy) == 0 && c.asked == "" || c.unanswered != nil || c.Actual == nil || c.Recorded == nil || c.Action == Replace {
		return nil
	}
	switch {
	case !removable(c.kind, c.Recorded):
		return fmt.Errorf("%w%s", errIrreplaceable, c.withdrawal())
	case c.rules.Spared:
		return errors.New("it would be deleted and made again in the same place, and destroy = false leaves it there" + c.withdrawal())
	}
	c.Action, c.inPlace = Replace, true
	c.Previous, c.before = c.Actual, c.at
	c.keeps, c.foreign = false, false
	c.desire(c.target.object, nil)
	return nil
}
