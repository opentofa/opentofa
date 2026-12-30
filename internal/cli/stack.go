// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// unitsDirectory holds what the units keep next to their stack.
const unitsDirectory = "units"

// open returns what a command works on: the configuration of a directory, or the
// units of its stack, each one after those it depends on. Only the unit that the
// options name is there, if they do.
func open(from source) (list []source, stack *config.Stack, err error) {
	stack, diags := config.ReadStack(from.dir)
	if diags.HasErrors() {
		return nil, nil, &configurationError{Diagnostics: diags, files: stack.Files}
	}
	if stack == nil {
		if from.unitName != "" {
			return nil, nil, fmt.Errorf("%s is not a stack: it has no unit", from.dir)
		}
		return []source{from}, nil, nil
	}
	if len(from.inputs) > 0 {
		return nil, nil, errors.New("a stack takes no -var: its units get their values from it, or from the environment")
	}
	for _, name := range stack.Order {
		if from.unitName != "" && from.unitName != name {
			continue
		}
		one := from
		one.stack, one.unit = stack, stack.Units[name]
		one.dir, one.home = one.unit.Dir, homeOf(stack, name)
		list = append(list, one)
	}
	if len(list) == 0 {
		return nil, nil, fmt.Errorf("the stack has no unit %q: it has %s", from.unitName, strings.Join(stack.Order, ", "))
	}
	return list, stack, nil
}

func homeOf(stack *config.Stack, name string) string {
	return filepath.Join(stack.Dir, state.Directory, unitsDirectory, name)
}

// one returns what a command that works on one configuration names.
func one(from source) (source, error) {
	if from.stack != nil {
		return from, nil
	}
	list, stack, err := open(from)
	if err != nil {
		return from, err
	}
	if stack != nil && from.unitName == "" {
		return from, fmt.Errorf("%s is a stack: name one of its units with -unit: %s", from.dir, strings.Join(stack.Order, ", "))
	}
	return list[0], nil
}

// errNotApplied reports a unit that has nothing to give yet.
type errNotApplied struct{ units []string }

func (e *errNotApplied) Error() string {
	return "it needs " + strings.Join(e.units, ", ") + ", not applied yet"
}

// fill gives a unit its values, from the states of those it depends on.
func (s *source) fill() error {
	if s.unit == nil || s.saved != nil {
		return nil
	}
	outputs := map[string]map[string]config.RemoteOutput{}
	missing := &errNotApplied{}
	for _, name := range s.unit.Dependencies {
		other := source{dir: s.stack.Units[name].Dir, home: homeOf(s.stack, name), stack: s.stack, unit: s.stack.Units[name]}
		recorded, err := readState(other)
		if err != nil {
			return fmt.Errorf("unit.%s: %w", name, err)
		}
		if !applied(recorded) {
			missing.units = append(missing.units, "unit."+name)
			continue
		}
		if outputs[name], err = plan.OutputValues(recorded.Outputs); err != nil {
			return fmt.Errorf("unit.%s: %w", name, err)
		}
	}
	if len(missing.units) > 0 {
		return missing
	}
	return s.give(outputs)
}

func (s *source) give(outputs map[string]map[string]config.RemoteOutput) error {
	s.outputs = outputs
	var diags hcl.Diagnostics
	if s.values, diags = s.stack.Inputs(s.unit, outputs); diags.HasErrors() {
		return &configurationError{Diagnostics: diags, files: s.stack.Files}
	}
	return nil
}

func readState(from source) (*state.State, error) {
	saved, _, err := store(from)
	if err != nil {
		return nil, err
	}
	return saved.Read()
}

// applied tells whether a state has anything: one that was destroyed has not.
func applied(recorded *state.State) bool { return countOf(recorded) > 0 || len(recorded.Outputs) > 0 }

func countOf(recorded *state.State) int { return len(recorded.Resources) + len(recorded.Objects) }

// eachUnit does a command on a configuration, or on each unit of a stack until one
// fails. The units come after those that depend on them when it is backwards.
func eachUnit(from source, backwards bool, stdout, stderr io.Writer, do func(source) int) int {
	list, stack, err := open(from)
	if err != nil {
		return failure(stderr, err)
	}
	if stack == nil {
		return do(from)
	}
	if backwards {
		slices.Reverse(list)
	}
	for i, one := range list {
		if code := printTo(stdout, separator(i)+paint(stdout, bold, "== "+one.unit.Address()+"\n")); code != ExitOK {
			return code
		}
		if code := do(one); code != ExitOK {
			var left []string
			for _, next := range list[i+1:] {
				left = append(left, next.unit.Address())
			}
			_, _ = fmt.Fprintf(stderr, "%s stopped at %s. For a command on it only, add -unit=%s.\n", paint(stderr, red, "tofa:"), one.unit.Address(), one.unit.Name)
			if len(left) > 0 {
				_, _ = fmt.Fprintf(stderr, "Not done: %s.\n", strings.Join(left, ", "))
			}
			return code
		}
	}
	if from.unitName == "" {
		if err := warnFormerUnits(stack, stderr); err != nil {
			return failure(stderr, err)
		}
	}
	return ExitOK
}

func separator(i int) string {
	if i == 0 {
		return ""
	}
	return "\n"
}

// warnFormerUnits tells which units are no longer declared and still manage
// something, as far as this computer knows.
func warnFormerUnits(stack *config.Stack, stderr io.Writer) error {
	entries, err := os.ReadDir(filepath.Join(stack.Dir, state.Directory, unitsDirectory))
	if err != nil {
		// Nothing was applied from here.
		return nil
	}
	for _, entry := range entries {
		name := entry.Name()
		if stack.Units[name] != nil {
			continue
		}
		recorded, err := readState(source{home: homeOf(stack, name), stack: stack, unit: &config.Unit{Name: name}})
		if err != nil {
			return fmt.Errorf("unit.%s, which is no longer declared: %w", name, err)
		}
		if count := countOf(recorded); count > 0 {
			_, _ = fmt.Fprintf(stderr, "%s unit.%s is no longer declared and still manages %d resources. To remove them, put it back, then run tofa destroy -unit=%s.\n", paint(stderr, yellow, "Warning:"), name, count, name)
		}
	}
	return nil
}
