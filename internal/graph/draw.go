// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package graph

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Group is a part of a drawing, in a frame that has its name. The whole drawing
// is a group without a name.
type Group struct {
	ID, Name string
	Nodes    []*Node
	Groups   []*Group
}

// ObjectShape is the shape of the objects of the providers.
const ObjectShape = "component"

// Node is a node of a drawing.
type Node struct {
	// ID is what the other nodes know it by, and Name what is shown.
	ID, Name string
	// Shape is one of the shapes of DOT, a box when it is empty.
	Shape string
	// After holds the IDs of the nodes that it waits for.
	After []string
}

// nodes returns the nodes of the group and of those inside it.
func (g *Group) nodes() []*Node {
	all := slices.Clone(g.Nodes)
	for _, inner := range g.Groups {
		all = append(all, inner.nodes()...)
	}
	return all
}

// Keep removes the nodes whose ID is not to be kept. What waited for one of them waits for what
// this one waited for.
func (g *Group) Keep(keeps func(id string) bool) {
	after := map[string][]string{}
	for _, node := range g.nodes() {
		after[node.ID] = node.After
	}
	var follow func(id string, seen map[string]bool) []string
	follow = func(id string, seen map[string]bool) []string {
		var found []string
		for _, before := range after[id] {
			if seen[before] {
				continue
			}
			seen[before] = true
			if keeps(before) {
				found = append(found, before)
			} else {
				found = append(found, follow(before, seen)...)
			}
		}
		return found
	}
	g.keep(keeps, func(id string) []string { return follow(id, map[string]bool{}) })
}

func (g *Group) keep(keeps func(id string) bool, after func(id string) []string) {
	g.Nodes = slices.DeleteFunc(g.Nodes, func(node *Node) bool { return !keeps(node.ID) })
	for _, node := range g.Nodes {
		node.After = after(node.ID)
	}
	for _, inner := range g.Groups {
		inner.keep(keeps, after)
	}
	g.Groups = slices.DeleteFunc(g.Groups, func(inner *Group) bool { return len(inner.nodes()) == 0 })
}

// Within puts the group in the frame of something larger, whose name then starts
// the IDs: another drawing can have the same ones.
func (g *Group) Within(name string) {
	g.rename(name + " ")
	g.ID, g.Name = name, name
	for _, node := range g.nodes() {
		node.ID = name + " " + node.ID
		for i := range node.After {
			node.After[i] = name + " " + node.After[i]
		}
	}
}

func (g *Group) rename(prefix string) {
	g.ID = prefix + g.ID
	for _, inner := range g.Groups {
		inner.rename(prefix)
	}
}

// End adds a node that comes after all the others of the group: it only waits for
// those that no other one waits for, and for what none of them does.
func (g *Group) End(end *Node) {
	waited := map[string]bool{}
	for _, node := range g.nodes() {
		for _, before := range node.After {
			waited[before] = true
		}
	}
	end.After = slices.DeleteFunc(slices.Clone(end.After), func(id string) bool { return waited[id] })
	for _, node := range g.nodes() {
		if !waited[node.ID] {
			end.After = append(end.After, node.ID)
		}
	}
	g.Nodes = append(g.Nodes, end)
}

// Follow has the whole group come after nodes that are out of it: only the first
// ones of the group are told to wait for them.
func (g *Group) Follow(ids []string) {
	inside := map[string]bool{}
	for _, node := range g.nodes() {
		inside[node.ID] = true
	}
	for _, node := range g.nodes() {
		if !slices.ContainsFunc(node.After, func(id string) bool { return inside[id] }) {
			node.After = slices.Concat(node.After, ids)
		}
	}
}

// Draw writes the group in the DOT language. An arrow goes from a node to one that
// it waits for. Those that are not in the drawing are left out. The text is the
// same for the same drawing.
func (g *Group) Draw(w io.Writer) error {
	out := bufio.NewWriter(w)
	// What comes first is on the left.
	_, _ = fmt.Fprint(out, "digraph {\n  rankdir = \"RL\"\n  node [shape = \"box\"]\n")
	g.draw(out, "  ")
	all := g.nodes()
	drawn := map[string]bool{}
	for _, node := range all {
		drawn[node.ID] = true
	}
	slices.SortFunc(all, byID)
	for _, node := range all {
		after := slices.Clone(node.After)
		slices.Sort(after)
		for _, before := range slices.Compact(after) {
			if drawn[before] {
				_, _ = fmt.Fprintf(out, "  %s -> %s\n", quote(node.ID), quote(before))
			}
		}
	}
	_, _ = fmt.Fprint(out, "}\n")
	// It keeps the first error.
	return out.Flush()
}

func (g *Group) draw(out io.Writer, indent string) {
	for _, node := range slices.SortedFunc(slices.Values(g.Nodes), byID) {
		shape := ""
		if node.Shape != "" {
			shape = ", shape = " + quote(node.Shape)
		}
		_, _ = fmt.Fprintf(out, "%s%s [label = %s%s]\n", indent, quote(node.ID), quote(node.Name), shape)
	}
	for _, inner := range slices.SortedFunc(slices.Values(g.Groups), func(a, b *Group) int { return cmp.Compare(a.ID, b.ID) }) {
		// Only a name that starts this way gets a frame.
		_, _ = fmt.Fprintf(out, "%ssubgraph %s {\n%s  label = %s\n", indent, quote("cluster "+inner.ID), indent, quote(inner.Name))
		inner.draw(out, indent+"  ")
		_, _ = fmt.Fprintf(out, "%s}\n", indent)
	}
}

func byID(a, b *Node) int { return cmp.Compare(a.ID, b.ID) }

// quote returns a text as DOT writes it. A backslash is doubled, or a label would
// take \N, \G or \n for something else.
func quote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}
