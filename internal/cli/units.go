// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/opentofa/opentofa/internal/plan"
)

// step is what is done of a unit.
type step int

const (
	waiting step = iota
	running
	succeeded
	failed
	// skipped is a unit that comes after one that failed.
	skipped
	// partial is a unit with something set aside, or that is set aside itself.
	partial
)

// together does a command on a configuration, or on the units of a stack: those that do
// not depend on each other at the same time, and the others once those that they
// depend on are done. A failure keeps what comes after it from starting, and the others
// go on. The units come after those that depend on them when it is backwards, and are
// shown in their order when it is ordered.
func together(from source, backwards, ordered bool, stdout, stderr io.Writer, do func(from source, stdout, stderr io.Writer) int) int {
	list, stack, err := open(from)
	if err != nil {
		return failure(stderr, err)
	}
	if stack == nil {
		return do(from, stdout, stderr)
	}
	if err := from.refuseAddresses(); err != nil {
		return failure(stderr, err)
	}
	if choice := from.options.Choice; choice != nil && from.unitName == "" {
		if err := chooseUnits(list, choice); err != nil {
			return failure(stderr, err)
		}
	}
	if backwards {
		slices.Reverse(list)
	}
	code := inOrder(list, backwards, ordered, stdout, stderr, do)
	if code == ExitOK && from.unitName == "" {
		if err := warnFormerUnits(stack, stderr); err != nil {
			return failure(stderr, err)
		}
	}
	return code
}

// inOrder does a command on units, each one after those of the list that it waits for,
// which come before it.
func inOrder(list []source, backwards, ordered bool, stdout, stderr io.Writer, do func(from source, stdout, stderr io.Writer) int) int {
	group := plan.NewGroup()
	defer group.Close()
	group.Limit(list[0].parallelism)
	limit := group.Parallelism()
	if list[0].options.Wave > 0 {
		// The machines of a wave are those of one unit.
		limit = 1
	}
	var titles []string
	for _, one := range list {
		titles = append(titles, one.unit.Address())
	}
	shown := newBlocks(titles, ordered, group.Interrupted(), stdout, stderr)
	shown.asks = list[0].asks
	defer plan.BeforeInterruption(shown.flush)()

	type result struct{ unit, code int }
	results, steps, codes := make(chan result), make([]step, len(list)), make([]int, len(list))
	started := 0
	halted := &atomic.Bool{}
	left := &gaps{units: map[string]gap{}, left: map[string]leftovers{}, backwards: backwards}
	for {
		for i, one := range list {
			if steps[i] != waiting {
				continue
			}
			ready := true
			for j, before := range list[:i] {
				first, next := before.unit, one.unit
				if backwards {
					first, next = next, first
				}
				if !slices.Contains(next.Dependencies, first.Name) {
					continue
				}
				switch steps[j] {
				case failed, skipped:
					steps[i] = skipped
				case waiting, running:
					ready = false
				}
			}
			if steps[i] == skipped {
				shown.list[i].end()
			} else if ready && started < limit && !group.IsInterrupted() && !halted.Load() {
				steps[i] = running
				started++
				one.group, one.ask, one.gaps, one.halted = group, shown.list[i].ask, left, halted
				if one.tolerant && !one.options.RefreshOnly {
					one.aside = left.reason(one)
				}
				go func() {
					shown.list[i].begin()
					code := do(one, shown.list[i].stdout(), shown.list[i].stderr())
					shown.list[i].end()
					results <- result{i, code}
				}()
			}
		}
		if started == 0 {
			break
		}
		ended := <-results
		started--
		steps[ended.unit], codes[ended.unit] = succeeded, ended.code
		if ended.code == incomplete {
			steps[ended.unit] = partial
		} else if ended.code != ExitOK {
			steps[ended.unit] = failed
		}
	}
	return summarize(list, steps, codes, group.IsInterrupted(), stderr)
}

// summarize tells which units failed and which ones were not started, and returns the
// exit code of the command.
func summarize(list []source, steps []step, codes []int, interrupted bool, stderr io.Writer) int {
	code := ExitOK
	var left, partly []string
	for i, one := range list {
		switch steps[i] {
		case failed:
			if code == ExitOK {
				code = codes[i]
			}
			advice := ""
			if one.stack != nil {
				advice = " For a command on it only, add -unit=" + one.unit.Name + "."
			}
			_, _ = fmt.Fprintf(stderr, "%s stopped at %s.%s\n", paint(stderr, red, "tofa:"), one.unit.Address(), advice)
		case partial:
			partly = append(partly, one.unit.Address())
		case waiting, skipped:
			left = append(left, one.unit.Address())
		}
	}
	if len(left) > 0 {
		if code == ExitOK && interrupted {
			code = ExitError
			_, _ = fmt.Fprintf(stderr, "%s interrupted\n", paint(stderr, red, "tofa:"))
		}
		_, _ = fmt.Fprintf(stderr, "Not done: %s.\n", strings.Join(left, ", "))
	}
	if len(partly) > 0 {
		_, _ = fmt.Fprintf(stderr, "Not complete: %s.\n", strings.Join(partly, ", "))
		if code == ExitOK {
			code = incomplete
		}
	}
	return code
}
