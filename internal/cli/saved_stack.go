// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// stackPlanner plans the units of a stack, to keep their plans together. A unit that
// needs what the plan of another one changes cannot be planned before the apply: it
// is left out, as well as what comes after it.
type stackPlanner struct {
	from  source
	mutex sync.Mutex
	units map[string]*plan.SavedUnit
	// changed holds the names of the outputs that each plan changes, or may change.
	changed map[string][]string
}

// planStack plans the units of a stack, and saves or describes their plans.
func planStack(from source, stack *config.Stack, stdout, stderr io.Writer) int {
	p := &stackPlanner{from: from, units: map[string]*plan.SavedUnit{}, changed: map[string][]string{}}
	shown := stdout
	if from.asJSON {
		shown = io.Discard
	}
	each := from
	each.out, each.asJSON = "", false
	planned := together(each, from.options.Destroy, true, shown, stderr, p.plan)
	if planned != ExitOK && planned != incomplete {
		return planned
	}
	names := slices.Clone(stack.Order)
	if from.options.Destroy {
		slices.Reverse(names)
	}
	var units []*plan.SavedUnit
	for _, name := range names {
		units = append(units, p.units[name])
	}
	saved := plan.NewSavedStack(units, from.options, stack.Clear)
	if from.out != "" {
		messages := stdout
		if from.asJSON {
			messages = stderr
		} else if code := printTo(stdout, "\n"); code != ExitOK {
			return code
		}
		if err := savePlan(saved, saved.Clear, from.out, messages, stderr); err != nil {
			return failure(stderr, err)
		}
	}
	if from.asJSON {
		if code := describeStack(saved, stdout, stderr); code != ExitOK {
			return code
		}
	}
	if from.document != "" {
		text, err := saved.Describe()
		if err == nil {
			err = os.WriteFile(from.document, append(text, '\n'), 0o600)
		}
		if err != nil {
			return failure(stderr, err)
		}
	}
	return planned
}

func describeStack(saved *plan.SavedStack, stdout, stderr io.Writer) int {
	text, err := saved.Describe()
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text)+"\n")
}

// plan plans a unit, once those that it comes after are.
func (p *stackPlanner) plan(from source, stdout, stderr io.Writer) int {
	unit := &plan.SavedUnit{Name: from.unit.Name, DependsOn: from.unit.Dependencies}
	saved, _, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	if unit.State, err = recorded.Sum(); err != nil {
		return failure(stderr, err)
	}
	unit.Home, unit.Bucket = from.home, saved.Bucket()
	without := func(reason string) int {
		unit.Reason = reason
		p.keep(unit, nil)
		if reason != "" {
			from.tellChanges()
		}
		return printTo(stdout, paintPlan(stdout, unit.Text()))
	}
	if from.options.Destroy && !applied(recorded) {
		return without("")
	}
	if from.aside != "" {
		if code := without(from.aside); code != ExitOK {
			return code
		}
		return from.leaveUnit()
	}
	var missing *errNotApplied
	err = from.fill()
	if errors.As(err, &missing) && from.unchosen {
		unit.Reason = from.noHost()
		p.keep(unit, nil)
		return printTo(stdout, paintPlan(stdout, unit.Text()))
	}
	if errors.As(err, &missing) {
		return without(missing.Error())
	}
	// The unit may need an output that the other one does not give yet.
	if reason := p.blocked(from); reason != "" {
		return without(reason)
	}
	if err != nil {
		return failure(stderr, err)
	}
	if unit.Read, err = readOf(from); err != nil {
		return failure(stderr, err)
	}
	from.keep = func(saved *plan.Saved) { unit.Plan = saved }
	changes, code := makePlan(from.options.Plan, from.options.Recalls(), from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	if unit.Plan.State != unit.State {
		_ = changes.Close()
		return failure(stderr, fmt.Errorf("the state of %s changed during the plan: %w", from.unit.Address(), plan.ErrStale))
	}
	unit.Home, unit.Bucket, unit.State = "", nil, ""
	p.keep(unit, changes.ChangedOutputs())
	if err := changes.Close(); err != nil {
		return failure(stderr, err)
	}
	return from.complete(changes, stderr)
}

func (p *stackPlanner) keep(unit *plan.SavedUnit, changed []string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.units[unit.Name], p.changed[unit.Name] = unit, changed
}

// blocked tells why a unit cannot be planned because of the plan of another one, and
// is empty when it can.
func (p *stackPlanner) blocked(from source) string {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if from.options.Destroy {
		// What still needs the unit stays.
		for _, name := range from.stack.Order {
			if slices.Contains(from.stack.Units[name].Dependencies, from.unit.Name) && p.units[name].Reason != "" {
				return "unit." + name + ", which needs it, is not planned"
			}
		}
		return ""
	}
	for _, name := range from.unit.Dependencies {
		if p.units[name].Reason != "" {
			return "unit." + name + ", which it needs, is not planned"
		}
		read, all := from.unit.Reads(name)
		changed := slices.DeleteFunc(slices.Clone(p.changed[name]), func(output string) bool {
			return !all && !slices.Contains(read, output)
		})
		if len(changed) > 0 {
			return "it reads what the plan of unit." + name + " changes (" + strings.Join(changed, ", ") + ")"
		}
	}
	return ""
}

// readOf returns what a unit reads of those that it depends on, as they are now.
func readOf(from source) (map[string]plan.SavedRead, error) {
	reads := map[string]plan.SavedRead{}
	for _, name := range from.unit.Dependencies {
		names, all := from.unit.Reads(name)
		if !all && len(names) == 0 {
			continue
		}
		other := source{dir: from.stack.Units[name].Dir, home: homeOf(from.stack, name), stack: from.stack, unit: from.stack.Units[name]}
		recorded, err := readState(other)
		if err != nil {
			return nil, fmt.Errorf("unit.%s: %w", name, err)
		}
		read := plan.SavedRead{All: all, Outputs: recorded.Outputs}
		if !all {
			read.Names, read.Outputs = names, map[string]*state.Output{}
			for _, output := range names {
				read.Outputs[output] = recorded.Outputs[output]
			}
		}
		reads[name] = read
	}
	return reads, nil
}

// titleOf returns the title of a unit of a saved plan.
func titleOf(stdout io.Writer, i int, unit *plan.SavedUnit) string {
	return separator(i) + paint(stdout, bold, "== unit."+harmless(unit.Name)+"\n")
}

// showSavedStack shows the plan of a stack.
func showSavedStack(saved *plan.SavedStack, asJSON bool, stdout, stderr io.Writer) int {
	if asJSON {
		return describeStack(saved, stdout, stderr)
	}
	var text strings.Builder
	for i, unit := range saved.Units {
		// Anyone can write a plan in clear: its text does not drive the terminal.
		text.WriteString(titleOf(stdout, i, unit) + paintPlan(stdout, harmless(unit.Text())))
	}
	return printTo(stdout, text.String())
}

// applySavedStack makes the changes of the plan of a stack. Nothing is done when the
// state of any unit changed. The plan of each unit is then made again just before its
// changes, and refused unless it is the same one.
func applySavedStack(from source, saved *plan.SavedStack, key string, stdout, stderr io.Writer) int {
	if from.unitName != "" {
		return usageError(stderr, "the saved plan of a stack is applied as a whole: apply takes no -unit with it")
	}
	if from.options.Wave > 0 && saved.Options.Wave > 0 {
		return usageError(stderr, hasWaves)
	}
	if from.options.Wave == 0 {
		from.options.Wave, from.options.MaxFailures = saved.Options.Wave, saved.Options.MaxFailures
	}
	units := map[string]*plan.SavedUnit{}
	var list []source
	var left []string
	for _, unit := range saved.Units {
		units[unit.Name] = unit
		recorded, err := stateOf(unit, saved.Clear, key)
		if err == nil {
			err = unit.CheckState(recorded)
		}
		if err == nil && unit.Plan != nil {
			err = isHere(unit.Plan)
		}
		if err != nil {
			return failure(stderr, err)
		}
		one := from
		one.unit = &config.Unit{Name: unit.Name, Dependencies: unit.DependsOn}
		list = append(list, one)
		if unit.Reason != "" {
			left = append(left, "unit."+unit.Name)
		}
	}
	code := ExitOK
	if len(list) > 0 {
		code = inOrder(list, saved.Options.Destroy, false, stdout, stderr, func(from source, stdout, stderr io.Writer) int {
			unit := units[from.unit.Name]
			if unit.Plan == nil {
				return printTo(stdout, paintPlan(stdout, unit.Text()))
			}
			for name := range unit.Read {
				other := units[name]
				if other == nil {
					return failure(stderr, fmt.Errorf("this plan has no unit.%s, which unit.%s reads", name, unit.Name))
				}
				recorded, err := stateOf(other, saved.Clear, key)
				if err == nil {
					err = unit.CheckRead(name, recorded.Outputs)
				}
				if err != nil {
					return failure(stderr, err)
				}
			}
			return applyPlan(from, unit.Plan, key, stdout, stderr)
		})
	}
	if len(left) > 0 {
		_, _ = fmt.Fprintf(stderr, "%s left as they are, because they were not planned: %s. Once this plan is applied, make another one.\n", paint(stderr, yellow, "Warning:"), strings.Join(left, ", "))
	}
	return code
}

// stateOf reads the state of a unit of a saved plan.
func stateOf(unit *plan.SavedUnit, inClear bool, key string) (*state.State, error) {
	home, bucket := unit.Place()
	store, err := place{home, bucket, inClear}.open(key)
	if err != nil {
		return nil, fmt.Errorf("unit.%s: %w", unit.Name, err)
	}
	recorded, err := store.Read()
	if err != nil {
		return nil, fmt.Errorf("unit.%s: %w", unit.Name, err)
	}
	return recorded, nil
}
