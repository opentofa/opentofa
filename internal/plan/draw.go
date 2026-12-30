// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/graph"
	"github.com/opentofa/opentofa/internal/state"
)

// DrawRemoval returns the graph of the removal of all that a state has. What
// depends on a resource is removed before it: the arrows are the other way round.
func DrawRemoval(saved *state.State) *graph.Group { return drawState(saved, true) }

// DrawManaged returns the graph of what a state has, each thing after what it depends on.
func DrawManaged(saved *state.State) *graph.Group { return drawState(saved, false) }

func drawState(saved *state.State, removal bool) *graph.Group {
	nodes := map[string]*graph.Node{}
	all := managed(saved)
	group := &graph.Group{}
	for address := range all {
		node := &graph.Node{ID: address, Name: address}
		if saved.Objects[address] != nil {
			node.Shape = graph.ObjectShape
		}
		nodes[address] = node
		group.Nodes = append(group.Nodes, node)
	}
	for address, dependsOn := range all {
		for _, before := range dependsOn {
			switch {
			case nodes[before] == nil:
			case removal:
				nodes[before].After = append(nodes[before].After, address)
			default:
				nodes[address].After = append(nodes[address].After, before)
			}
		}
	}
	return group
}

// Draw returns the graph of what a saved plan is about: its whole configuration, or only what
// it changes. What is only removed has no arrow.
func (s *Saved) Draw(engine config.Engine, onlyChanges bool) (*graph.Group, hcl.Diagnostics) {
	configuration, diags := s.Configuration.Load(engine)
	if diags.HasErrors() {
		return nil, diags
	}
	group := configuration.Draw()
	if !onlyChanges {
		return group, diags
	}
	left := map[string]bool{}
	for address, change := range s.Changes {
		if change.Action != None {
			left[address] = true
		}
	}
	group.Keep(func(id string) bool { return left[id] })
	for _, address := range slices.Sorted(maps.Keys(left)) {
		if configuration.Resources[address] == nil && configuration.Actions[address] == nil {
			group.Nodes = append(group.Nodes, &graph.Node{ID: address, Name: address})
		}
	}
	return group, diags
}
