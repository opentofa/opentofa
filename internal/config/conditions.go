// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// The blocks that hold the conditions of a resource, of a data source or of an output.
const (
	precondition  = "precondition"
	postcondition = "postcondition"
	// selfRoot names, in a postcondition, the object that it is about.
	selfRoot = "self"
)

// conditions are what must be true before and after something is handled.
type conditions struct {
	before, after []assertion
}

// decodeConditions reads the conditions among the blocks.
func decodeConditions(blocks hcl.Blocks) (list conditions, diags hcl.Diagnostics) {
	for _, block := range blocks {
		if block.Type != precondition && block.Type != postcondition {
			continue
		}
		one, oneDiags := decodeAssertion(block)
		if diags = append(diags, oneDiags...); oneDiags.HasErrors() {
			continue
		}
		if block.Type == postcondition {
			list.after = append(list.after, one)
			continue
		}
		for _, expr := range one.expressions() {
			for _, reference := range expr.Variables() {
				if reference.RootName() == selfRoot {
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid reference",
						Detail:   "A precondition is checked before there is an object: only a postcondition has self.",
						Subject:  reference.SourceRange().Ptr(),
					})
				}
			}
		}
		list.before = append(list.before, one)
	}
	return list, diags
}

func (a assertion) expressions() []hcl.Expression {
	if a.message == nil {
		return []hcl.Expression{a.condition}
	}
	return []hcl.Expression{a.condition, a.message}
}

// expressions returns those of all the conditions.
func (c conditions) expressions() []hcl.Expression {
	var list []hcl.Expression
	for _, one := range slices.Concat(c.before, c.after) {
		list = append(list, one.expressions()...)
	}
	return list
}

// selves returns the ranges of the references to self.
func (c conditions) selves() map[hcl.Range]bool {
	found := map[hcl.Range]bool{}
	for _, one := range c.after {
		for _, expr := range one.expressions() {
			for _, reference := range expr.Variables() {
				if reference.RootName() == selfRoot {
					found[reference.SourceRange()] = true
				}
			}
		}
	}
	return found
}

// Conditions tell what the conditions of a configuration gave, those of its modules
// included. A nil one has none.
type Conditions struct {
	results map[Moment]*Result
}

// Moment is when conditions are checked: before or after what an address names is
// handled.
type Moment struct {
	Address string
	After   bool
}

// Result is what conditions gave.
type Result struct {
	// Failed holds the errors of those that are false, or that cannot be evaluated.
	Failed hcl.Diagnostics
	// Waiting tells that the value of one is not known yet.
	Waiting bool
	Range   hcl.Range
	// Needs holds the addresses of the resources and of the data sources that they come
	// from.
	Needs []string
}

// Failed returns the errors of the conditions that are false.
func (c *Config) Failed() hcl.Diagnostics { return c.FailedExcept(nil) }

// FailedExcept leaves out those that a function tells not to consider.
func (c *Config) FailedExcept(leave func(Moment, *Result) bool) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, moment := range c.Conditions.moments() {
		if result := c.Conditions.results[moment]; leave == nil || !leave(moment, result) {
			diags = append(diags, result.Failed...)
		}
	}
	return c.withoutSecrets(diags)
}

// Waiting returns the conditions whose value is not known yet.
func (c *Conditions) Waiting() map[Moment]*Result {
	waiting := map[Moment]*Result{}
	for _, moment := range c.moments() {
		if result := c.results[moment]; result.Waiting {
			waiting[moment] = result
		}
	}
	return waiting
}

// At returns what the conditions of a moment gave, nil when all are true.
func (c *Conditions) At(moment Moment) *Result { return c.results[moment] }

func (c *Conditions) moments() []Moment {
	if c == nil {
		return nil
	}
	return slices.SortedFunc(maps.Keys(c.results), func(a, b Moment) int {
		one, other := c.results[a].Range, c.results[b].Range
		if one.Filename != other.Filename {
			return strings.Compare(one.Filename, other.Filename)
		}
		if one.Start.Byte != other.Start.Byte {
			return one.Start.Byte - other.Start.Byte
		}
		return strings.Compare(a.Address, b.Address)
	})
}

// verdict is what conditions give together.
type verdict int

const (
	passed verdict = iota
	waiting
	failed
)

// check evaluates the conditions of a moment and keeps what they give. Nothing is
// checked when nothing will be made of it.
func (r *resolver) check(moment Moment, list []assertion, known scope) verdict {
	if len(list) == 0 || r.engine != nil && !r.engine.Judges() {
		return passed
	}
	result := &Result{Range: list[0].condition.Range()}
	what := precondition
	if moment.After {
		what = postcondition
	}
	for _, one := range list {
		value, diags := known.of(one.condition)
		if value, _ = value.UnmarkDeep(); !diags.HasErrors() && !value.IsKnown() {
			result.Waiting = true
			continue
		}
		result.Failed = append(result.Failed, known.judge(one, one.condition.Range(), fmt.Sprintf("The %s of %s is false", what, moment.Address), false)...)
	}
	switch {
	case result.Failed.HasErrors():
		result.Waiting = false
	case !result.Waiting:
		return passed
	}
	for _, one := range list {
		dependencies, needs := split(r.dependencies(known, one.expressions()))
		result.Needs = union(result.Needs, dependencies, needs)
	}
	r.conditions.results[moment] = result
	if result.Waiting {
		return waiting
	}
	return failed
}

// and gives a meaning to self.
func (s scope) and(name string, value cty.Value) scope {
	local := maps.Clone(s.local)
	if local == nil {
		local = map[string]cty.Value{}
	}
	local[name] = value
	return s.with(local)
}
