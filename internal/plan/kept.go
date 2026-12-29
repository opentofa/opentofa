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
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// keptBy returns what the ignored arguments of a resource give to its object. Those
// that identify the object are never ignored.
func keptBy(declared *config.Resource, kind resource.Type) (*resource.Kept, hcl.Diagnostics) {
	if declared.Ignored == nil {
		return nil, nil
	}
	arguments := kind.Arguments()
	free := maps.Clone(arguments)
	maps.DeleteFunc(free, func(name string, _ resource.Argument) bool { return resource.Identifies(kind, name) })
	if declared.Ignored.All {
		return resource.Keep(kind, slices.Collect(maps.Keys(free))), nil
	}
	var list []string
	var diags hcl.Diagnostics
	for _, argument := range declared.Ignored.Arguments {
		name, problem := argument.RootName(), ""
		_, known := arguments[name]
		_, ignorable := free[name]
		switch {
		case !known:
			problem = fmt.Sprintf("A resource %q has no argument %q that can be ignored. The arguments are: %s.", declared.Type, name, names(free))
		case !ignorable:
			problem = fmt.Sprintf("The argument %q tells which object is managed: its changes cannot be ignored.", name)
		case len(argument) > 1:
			problem = fmt.Sprintf("The argument %q can only be ignored as a whole.", name)
		}
		if problem != "" {
			diags = append(diags, config.WrongArgument(argument, problem))
			continue
		}
		list = append(list, name)
	}
	return resource.Keep(kind, list), diags
}

// existing returns the object that is declared once what is ignored stays as it was
// found. It is nil when another value is not known yet. Last is the resource of
// the state that has the object, nil when there is none.
func (t target) existing(found *resource.Object, last *state.Resource) *resource.Object {
	if t.kept == nil {
		return t.object
	}
	if slices.ContainsFunc(t.unknown, func(name string) bool { return t.needs(name, last) }) {
		return nil
	}
	return t.kept.Object(t.values, found, optionsOf(last))
}

// needs tells whether the value of an argument is used for an object that exists.
func (t target) needs(name string, last *state.Resource) bool {
	return t.kept.Needs(name, optionsOf(last))
}

// optionsOf returns the options of a resource of the state, nil without any
// resource.
func optionsOf(last *state.Resource) map[string]string {
	if last != nil && last.Options == nil {
		return map[string]string{}
	}
	if last == nil {
		return nil
	}
	return last.Options
}

// ignoredText names what is left as it is.
func (c *Change) ignoredText() string { return strings.Join(c.target.kept.Names(), ", ") }

// rest returns an object without what stays as it is, to compare what does not.
func (c *Change) rest(object *resource.Object) *resource.Object {
	if !c.keeps {
		return object
	}
	return c.target.kept.Without(object)
}

// rebase makes a change start from the object that is on the machine now: what is
// ignored may have changed since the plan was made.
func (c *Change) rebase(current *resource.Object) error {
	switch {
	case !c.keeps:
		return nil
	case current != nil:
		c.Desired = c.target.existing(current, c.keptFrom)
	default:
		// It is made again, with all that is declared.
		c.keeps, c.Desired = false, c.target.object
	}
	if c.Desired == nil {
		return errors.New("it depends on a value that is still unknown")
	}
	return nil
}

// overwrites tells whether a change replaces the content of the object.
func (c *Change) overwrites() bool {
	if c.keeps && c.target.kept.Content() {
		return false
	}
	return c.deferred != nil || c.Desired.Content != nil
}

// declaredValues returns the values that are declared, without those that are
// ignored.
func (c *Change) declaredValues() map[string]cty.Value {
	values := c.deferred.target.declared.Value.AsValueMap()
	maps.DeleteFunc(values, func(name string, _ cty.Value) bool { return c.keeps && !c.target.needs(name, c.keptFrom) })
	return values
}

// sameBrought tells whether what came with an object is as last applied.
func sameBrought(actual *resource.Object, applied *state.Resource, kept *resource.Kept) bool {
	if !kept.Versions() {
		return maps.Equal(actual.Brought, applied.Brought)
	}
	return maps.EqualFunc(actual.Brought, applied.Brought, func(string, string) bool { return true })
}

// keptContent tells whether the content of an object that exists can differ from the
// one last applied. The other versions of a package have other files.
func keptContent(actual *resource.Object, applied *state.Resource, kept *resource.Kept) bool {
	return kept.Content() || kept.Versions() && (actual.Attributes["version"] != applied.Attributes["version"] || !maps.Equal(actual.Brought, applied.Brought))
}
