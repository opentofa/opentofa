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

// matchedBy returns what is ignored in the texts of a resource.
func matchedBy(declared *config.Resource, kind resource.Type) (*resource.Matches, hcl.Diagnostics) {
	if declared.Ignored == nil || len(declared.Ignored.Matches) == 0 {
		return nil, nil
	}
	arguments := kind.Arguments()
	texts := maps.Clone(arguments)
	maps.DeleteFunc(texts, func(name string, argument resource.Argument) bool {
		return !argument.Text || resource.Identifies(kind, name)
	})
	usable := "No argument of this type can have ignored parts."
	if len(texts) > 0 {
		usable = fmt.Sprintf("The arguments that can have ignored parts are: %s.", names(texts))
	}
	expressions := map[string][]string{}
	var diags hcl.Diagnostics
	for _, one := range declared.Ignored.Matches {
		argument, known := arguments[one.Argument]
		_, usual := texts[one.Argument]
		problem := ""
		switch {
		case !known:
			problem = fmt.Sprintf("A resource %q has no argument %q.", declared.Type, one.Argument)
		case resource.Identifies(kind, one.Argument):
			problem = fmt.Sprintf("The argument %q tells which object is managed: no part of it can be ignored.", one.Argument)
		case argument.Option:
			problem = fmt.Sprintf("The argument %q is not read on the machine: nothing is compared with it.", one.Argument)
		case !usual:
			problem = fmt.Sprintf("The argument %q is not a free text: ignore_changes = [%[1]s] ignores it as a whole.", one.Argument)
		}
		if problem != "" {
			diags = append(diags, one.Wrong(problem+" "+usable))
			continue
		}
		expressions[one.Argument] = one.Expressions
	}
	if diags.HasErrors() {
		return nil, diags
	}
	matches, err := resource.Match(kind, expressions)
	if err != nil {
		return nil, hcl.Diagnostics{failure("Invalid ignore_matches", err, declared.Range.Ptr())}
	}
	return matches, nil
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

// desire tells what an object becomes, given the one that was found: a text that
// only differs in what is ignored stays as it is.
func (c *Change) desire(desired, found *resource.Object) {
	c.Desired, c.matched = c.target.matches.Keep(desired, found)
	// The secret that was written may still be there, whatever is declared now.
	c.sensitive = c.sensitive || (len(c.matched) > 0 || c.keeps && c.target.kept.Content()) && c.keptFrom != nil && c.keptFrom.Sensitive
}

// matchedContent tells whether the content only differs in what is ignored.
func (c *Change) matchedContent() bool {
	return slices.ContainsFunc(c.matched, func(name string) bool { return c.kind.Arguments()[name].Content })
}

// ignoredText names what is left as it is.
func (c *Change) ignoredText() string {
	return strings.Join(union(c.target.kept.Names(), c.matched), ", ")
}

// rest returns an object without what stays as it is or is ignored, to compare what
// is not.
func (c *Change) rest(object *resource.Object) *resource.Object {
	if c.keeps {
		object = c.target.kept.Without(object)
	}
	return c.at.matches.Erase(object)
}

// rebase makes a change start from the object that is on the machine now: what is
// ignored may have changed since the plan was made.
func (c *Change) rebase(current *resource.Object) error {
	if !c.keeps && c.target.matches == nil || c.inPlace {
		return nil
	}
	desired := c.target.object
	if c.keeps && current != nil {
		desired = c.target.existing(current, c.keptFrom)
	} else {
		// It may be made again, with all that is declared.
		c.keeps = false
	}
	if desired == nil {
		return errors.New("it depends on a value that is still unknown")
	}
	c.desire(desired, current)
	return nil
}

// overwrites tells whether a change replaces the content of the object.
func (c *Change) overwrites() bool {
	if c.keeps && c.target.kept.Content() || c.matchedContent() {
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
