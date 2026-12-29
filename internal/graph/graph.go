// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package graph orders nodes after the nodes they depend on.
package graph

import (
	"maps"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/logging"
)

// Graph holds nodes, identified by a name, and their dependencies.
type Graph struct {
	dependencies map[string]map[string]bool
}

// New returns an empty graph.
func New() *Graph {
	return &Graph{dependencies: map[string]map[string]bool{}}
}

// Add adds a node and the nodes it depends on. A node can be added several
// times: its dependencies add up.
func (g *Graph) Add(node string, dependencies ...string) {
	if g.dependencies[node] == nil {
		g.dependencies[node] = map[string]bool{}
	}
	for _, dependency := range dependencies {
		g.dependencies[node][dependency] = true
		g.Add(dependency)
	}
}

// CycleError reports nodes that depend on each other.
type CycleError struct {
	// Nodes is the cycle: each node depends on the next one and the last one
	// on the first.
	Nodes []string
}

func (e *CycleError) Error() string {
	return "dependency cycle: " + strings.Join(append(slices.Clone(e.Nodes), e.Nodes[0]), " -> ")
}

// Order returns every node after its dependencies. The order is the same for
// the same graph. The error is a *CycleError when there is no such order.
func (g *Graph) Order() ([]string, error) {
	order := make([]string, 0, len(g.dependencies))
	done := map[string]bool{}
	var path []string

	var visit func(node string) error
	visit = func(node string) error {
		if done[node] {
			return nil
		}
		if start := slices.Index(path, node); start >= 0 {
			return &CycleError{Nodes: slices.Clone(path[start:])}
		}
		path = append(path, node)
		for _, dependency := range slices.Sorted(maps.Keys(g.dependencies[node])) {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		path = path[:len(path)-1]
		done[node] = true
		order = append(order, node)
		return nil
	}
	for _, node := range slices.Sorted(maps.Keys(g.dependencies)) {
		if err := visit(node); err != nil {
			return nil, err
		}
	}
	logging.Debug("graph ordered", "nodes", len(order))
	if logging.Enabled(logging.LevelTrace) {
		for i, node := range order {
			logging.Trace("node of the graph", "rank", i+1, "node", node, "after", strings.Join(slices.Sorted(maps.Keys(g.dependencies[node])), " "))
		}
	}
	return order, nil
}
