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

// showGraph writes what waits for what in the DOT language, without reaching any
// host.
func showGraph(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("graph")
	removal := false
	flags.Func("type", func(text string) error {
		if text != "plan" && text != "plan-destroy" {
			return errors.New("it is plan or plan-destroy")
		}
		removal = text == "plan-destroy"
		return nil
	})
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	draw := drawConfiguration
	if removal {
		draw = drawRemoval
	}
	drawing, code := draw(from, stderr)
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

func drawRemoval(from source, stderr io.Writer) (*graph.Group, int) {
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
		drawing := plan.DrawRemoval(recorded)
		if stack == nil {
			return drawing, ExitOK
		}
		drawings[one.unit.Name] = drawing
	}
	return drawStack(stack, from.unitName, true, drawings), ExitOK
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
