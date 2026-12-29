// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"github.com/opentofa/opentofa/internal/graph"
	"github.com/opentofa/opentofa/internal/state"
)

// DrawRemoval returns the graph of the removal of all that a state has. What
// depends on a resource is removed before it: the arrows are the other way round.
func DrawRemoval(saved *state.State) *graph.Group {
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
			if node := nodes[before]; node != nil {
				node.After = append(node.After, address)
			}
		}
	}
	return group
}
