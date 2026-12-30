// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/graph"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// The values of the option -type.
const (
	drawsPlan    = "plan"
	drawsRefresh = "plan-refresh-only"
	drawsRemoval = "plan-destroy"
	drawsApply   = "apply"
)

// showGraph writes what waits for what in the DOT language, without reaching any
// host.
func showGraph(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("graph")
	planned, draw := flags.String("plan"), ""
	flags.Func("type", func(text string) error {
		switch text {
		case drawsPlan, drawsRefresh, drawsRemoval, drawsApply:
			draw = text
			return nil
		}
		return errors.New("it is plan, plan-refresh-only, plan-destroy or apply")
	})
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	var drawing *graph.Group
	switch {
	case *planned != "":
		if draw != "" && draw != drawsPlan && draw != drawsApply {
			return usageError(stderr, "with -plan, -type is plan for all that the saved plan looked at, or apply for its changes alone")
		}
		if from.hasValues() || from.unitName != "" {
			return usageError(stderr, "a saved plan has its values and its units: graph takes neither -var, -var-file nor -unit with -plan")
		}
		drawing, code = drawSaved(*planned, draw != drawsPlan, stderr)
	case draw == drawsApply:
		return usageError(stderr, "-type=apply draws the changes of a saved plan: name it with -plan")
	case draw == drawsRefresh:
		drawing, code = drawStates(from, false, stderr)
	case draw == drawsRemoval:
		drawing, code = drawStates(from, true, stderr)
	default:
		drawing, code = drawConfiguration(from, stderr)
	}
	if code != ExitOK {
		return code
	}
	if err := drawing.Draw(stdout); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}

func drawConfiguration(from source, stderr io.Writer) (*graph.Group, int) {
	_, stack, err := open(from)
	if err != nil {
		return nil, failure(stderr, err)
	}
	if stack == nil {
		_, drawing, code := drawOne(from, stderr)
		return drawing, code
	}
	// Those before a unit tell which outputs it gets.
	all := from
	all.unitName = ""
	list, _, err := open(all)
	if err != nil {
		return nil, failure(stderr, err)
	}
	outputs := map[string]map[string]config.RemoteOutput{}
	drawings := map[string]*graph.Group{}
	for _, one := range list {
		if err := one.give(outputs); err != nil {
			return nil, failure(stderr, err)
		}
		configuration, drawing, code := drawOne(one, stderr)
		if code != ExitOK {
			return nil, code
		}
		outputs[one.unit.Name], drawings[one.unit.Name] = unknownOutputs(configuration), drawing
	}
	return drawStack(stack, from.unitName, false, drawings), ExitOK
}

func drawOne(from source, stderr io.Writer) (*config.Config, *graph.Group, int) {
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	configuration, diags := from.load(engine)
	if code := report(stderr, configuration, diags); code != ExitOK {
		return nil, nil, code
	}
	return configuration, configuration.Draw(), ExitOK
}

// drawSaved draws a saved plan.
func drawSaved(path string, onlyChanges bool, stderr io.Writer) (*graph.Group, int) {
	saved, stack, _, err := readPlan(path)
	if err != nil {
		return nil, failure(stderr, err)
	}
	if stack != nil {
		return nil, failure(stderr, errors.New(path+" is the plan of a stack: graph draws the one of a unit, or the stack without -plan"))
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(saved.Configuration.Dir))
	defer engine.Close()
	drawing, diags := saved.Draw(engine, onlyChanges)
	return drawing, report(stderr, &config.Config{}, diags)
}

// drawStates draws what the states have, in the order of its removal or not.
func drawStates(from source, removal bool, stderr io.Writer) (*graph.Group, int) {
	list, stack, err := open(from)
	if err != nil {
		return nil, failure(stderr, err)
	}
	drawings := map[string]*graph.Group{}
	for _, one := range list {
		recorded, err := readState(one)
		if err != nil {
			return nil, failure(stderr, err)
		}
		drawing := plan.DrawManaged(recorded)
		if removal {
			drawing = plan.DrawRemoval(recorded)
		}
		if stack == nil {
			return drawing, ExitOK
		}
		drawings[one.unit.Name] = drawing
	}
	return drawStack(stack, from.unitName, removal, drawings), ExitOK
}

// drawStack puts the units in one drawing, each one after those it depends on, or
// before them when they are removed. Only one is there if it has a name.
func drawStack(stack *config.Stack, name string, removal bool, drawings map[string]*graph.Group) *graph.Group {
	whole := &graph.Group{}
	for _, one := range stack.Order {
		if name != "" && name != one {
			continue
		}
		unit, drawing := stack.Units[one], drawings[one]
		var after []string
		for _, other := range stack.Order {
			first, last := unit, stack.Units[other]
			if removal {
				first, last = last, first
			}
			if slices.Contains(first.Dependencies, last.Name) {
				after = append(after, stack.Units[other].Address())
			}
		}
		drawing.Within(unit.Address())
		drawing.Follow(after)
		drawing.End(&graph.Node{ID: unit.Address(), Name: unit.Address(), Shape: "ellipse", After: after})
		whole.Groups = append(whole.Groups, drawing)
	}
	return whole
}
