// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/opentofa/opentofa/internal/plan"
)

// gaps holds what the units of a stack leave because of the machines that cannot be
// reached, by the name of the unit.
type gaps struct {
	mutex sync.Mutex
	units map[string]gap
}

// gap is what a unit leaves: some outputs, or the whole unit.
type gap struct {
	outputs []string
	whole   bool
}

func (g *gaps) add(unit string, left gap) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.units[unit] = left
}

// reason tells why a unit is left as it is because of the ones before it, and is empty when
// it is not.
func (g *gaps) reason(from source, backwards bool) string {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	if backwards {
		for _, name := range from.stack.Order {
			if _, ok := g.units[name]; ok && slices.Contains(from.stack.Units[name].Dependencies, from.unit.Name) {
				return "unit." + name + ", which needs it, is not complete"
			}
		}
		return ""
	}
	for _, name := range from.unit.Dependencies {
		left, ok := g.units[name]
		if !ok {
			continue
		}
		read, all := from.unit.Reads(name)
		outputs := slices.DeleteFunc(slices.Clone(left.outputs), func(output string) bool { return !all && !slices.Contains(read, output) })
		switch {
		case left.whole:
			return "unit." + name + ", which it needs, is set aside"
		case len(outputs) > 0:
			return "it reads what is set aside in unit." + name + " (" + strings.Join(outputs, ", ") + ")"
		case !all && len(read) == 0:
			return "it comes after unit." + name + ", which is not complete"
		}
	}
	return ""
}

// leave tells that a unit is left as it is.
func (s source) leave(stdout io.Writer) int {
	if code := printTo(stdout, paint(stdout, yellow, "Not planned:")+" "+s.aside+".\n"); code != ExitOK {
		return code
	}
	return s.leaveUnit()
}

func (s source) leaveUnit() int {
	s.gaps.add(s.unit.Name, gap{whole: true})
	return incomplete
}

// complete returns the exit code of what was done, and tells when it left something because
// of the machines that cannot be reached: nothing should take it for a success.
func (s source) complete(changes *plan.Plan, stderr io.Writer) int {
	aside := changes.Aside()
	if len(aside) == 0 {
		return ExitOK
	}
	if s.gaps != nil && s.unit != nil {
		s.gaps.add(s.unit.Name, gap{outputs: changes.AsideOutputs()})
	}
	var machines []string
	for _, one := range changes.Away() {
		machines = append(machines, one.Name())
	}
	_, _ = fmt.Fprintf(stderr, "%s not complete: %d set aside, as these machines cannot be reached: %s\n", paint(stderr, red, "tofa:"), len(aside), harmless(strings.Join(machines, ", ")))
	return incomplete
}
