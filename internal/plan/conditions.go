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

	"github.com/opentofa/opentofa/internal/config"
)

// conditionsOf returns the conditions to check during the apply. The others must be
// true.
func conditionsOf(configuration *config.Config) (map[config.Moment]*config.Result, hcl.Diagnostics) {
	engine := engineOf(configuration)
	leave := engine.leavesConditions
	diags := configuration.FailedExcept(leave)
	waiting := configuration.Conditions.Waiting()
	maps.DeleteFunc(waiting, leave)
	// After an error, some values are only unknown because of it.
	if !diags.HasErrors() && !later(configuration) {
		for moment, result := range waiting {
			diags = append(diags, unknownValue(configuration, "A condition of "+moment.Address, result.Range))
		}
	}
	return waiting, diags
}

// judged makes a change between its preconditions and its postconditions, for those that
// were not known before.
func (p *Plan) judged(change *Change, apply func() error) error {
	if change.operation != nil {
		return apply()
	}
	if err := p.judge(config.Moment{Address: change.Address}); err != nil {
		return err
	}
	if err := apply(); err != nil {
		return err
	}
	return p.judge(config.Moment{Address: change.Address, After: true})
}

var errUnjudged = errors.New("one of its conditions is still unknown")

func (p *Plan) judge(moment config.Moment) error {
	if p.conditions[moment] == nil {
		return nil
	}
	current, err := p.evaluate()
	if err != nil {
		return err
	}
	switch result := current.Conditions.At(moment); {
	case result == nil:
		return nil
	case result.Failed.HasErrors():
		return withoutPosition(result.Failed)
	}
	return fmt.Errorf("%s: %w", moment.Address, errUnjudged)
}

// judgeRest checks the conditions that go with no change, once the changes are made:
// those of the data sources and of the outputs. After a failure, some may not be known.
func (p *Plan) judgeRest(stopped bool) []error {
	changed := map[string]bool{}
	for _, change := range p.Changes {
		changed[change.Address] = true
	}
	var errs []error
	for moment := range p.conditions {
		if changed[moment.Address] {
			continue
		}
		err := p.judge(moment)
		if err == nil || stopped && errors.Is(err, errUnjudged) {
			continue
		}
		if !slices.ContainsFunc(errs, func(other error) bool { return other.Error() == err.Error() }) {
			errs = append(errs, err)
		}
	}
	slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	return errs
}

// showConditions names what has conditions that the apply checks.
func (p *Plan) showConditions(text *strings.Builder) {
	var names []string
	for moment := range p.conditions {
		what := "precondition of "
		if moment.After {
			what = "postcondition of "
		}
		names = append(names, what+moment.Address)
	}
	if len(names) > 0 {
		slices.Sort(names)
		text.WriteString("Conditions that are only known during the apply:\n  " + strings.Join(names, "\n  ") + "\n\n")
	}
}
