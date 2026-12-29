// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/graph"
)

// shapes holds the shape of what is drawn, by start of its address. The resources
// of the machines have none, and an end is what comes after a whole module.
var shapes = map[string]string{
	"host":         "box3d",
	"provider":     "diamond",
	"remote_state": "cylinder",
	"module":       "ellipse",
	tunnelRoot:     "cds",
	dataRoot:       "note",
	actionRoot:     "hexagon",
}

// Draw returns the graph of a configuration evaluated without any error: an arrow goes from an
// instance to each one that its block names, directly or through variables and
// local values. A module has a frame, and a node that comes after all of it.
func (c *Config) Draw() *graph.Group {
	if c.resolver == nil {
		return &graph.Group{}
	}
	d := &drawer{resolver: c.resolver, locals: map[string][]string{}}
	d.top = d
	return d.draw()
}

// drawer draws what a resolver has evaluated.
type drawer struct {
	*resolver
	// top is the drawer of the configuration, the only one that has hosts.
	top *drawer
	// given holds what the variables of a module come from, by address.
	given map[string][]string
	// locals holds what the local values come from, once it is known.
	locals map[string][]string
}

func (d *drawer) draw() *graph.Group {
	group := &graph.Group{}
	for _, address := range slices.Sorted(maps.Keys(d.nodes)) {
		current := d.nodes[address]
		if name, ok := strings.CutPrefix(address, providerNode("")); ok {
			group.Nodes = append(group.Nodes, &graph.Node{ID: address, Name: "provider." + name, Shape: shapes["provider"], After: d.origins(d.known, current)})
			continue
		}
		root, _, _ := strings.Cut(address, ".")
		if root == "var" || root == "local" || strings.HasPrefix(address, outputNode("")) {
			// They only give values: what uses them has an arrow to their origin.
			continue
		}
		// It was evaluated without an error.
		instances, _ := current.repetition.instances(d.known)
		for _, one := range instances {
			known := d.known.with(one.variables)
			id := d.prefix + address + one.suffix
			node := &graph.Node{ID: id, Name: id, Shape: shapes[root], After: d.origins(known, current)}
			if root == "module" {
				group.Groups = append(group.Groups, d.module(node, d.Modules[strings.TrimPrefix(address, "module.")], known, current))
				continue
			}
			if source := d.providerOf(root); source != nil && shapes[root] == "" {
				node.Shape = graph.ObjectShape
				node.After = append(node.After, providerNode(source.Name))
			}
			if root == dataRoot {
				typeName := strings.Split(address, ".")[1]
				node.After = append(node.After, providerNode(d.providerOf(typeName).Name))
			}
			group.Nodes = append(group.Nodes, node)
		}
	}
	return group
}

// module draws an instance of a module, given the node of its end.
func (d *drawer) module(end *graph.Node, block *Module, known scope, current node) *graph.Group {
	given := map[string][]string{}
	for name, attribute := range block.Attributes {
		given["var."+name] = d.uses(known, attribute.Expr)
	}
	group := (&drawer{resolver: d.called[end.ID], top: d.top, given: given, locals: map[string][]string{}}).draw()
	group.ID, group.Name = end.ID, end.ID
	var after []string
	for _, l := range current.links {
		after = append(after, d.linkedTo(known, l)...)
	}
	group.Follow(after)
	group.End(end)
	return group
}

// origins returns the IDs of the nodes that a declaration names, directly or
// through values.
func (d *drawer) origins(known scope, current node) []string {
	var found []string
	for _, expr := range current.repetition.expressions() {
		for _, id := range d.uses(d.known, expr) {
			if strings.HasPrefix(id, "host.") {
				// A loop over hosts only takes their names: each instance has an
				// arrow to its own host.
				found = append(found, d.top.behind(id)...)
			} else {
				found = append(found, id)
			}
		}
	}
	for _, expr := range current.expressions {
		found = append(found, d.uses(known, expr)...)
	}
	for _, reference := range current.references {
		block, _ := target(reference)
		found = append(found, d.named(known, block, nil)...)
	}
	for _, l := range current.links {
		found = append(found, d.linkedTo(known, l)...)
	}
	return found
}

// behind returns the IDs of the nodes that a host names.
func (d *drawer) behind(id string) []string {
	block, _, _ := strings.Cut(id, "[")
	current := d.nodes[block]
	instances, _ := current.repetition.instances(d.known)
	for _, one := range instances {
		if block+one.suffix == id {
			return d.origins(d.known.with(one.variables), current)
		}
	}
	return nil
}

func (d *drawer) uses(known scope, expr hcl.Expression) []string {
	var found []string
	for _, use := range uses(expr) {
		found = append(found, d.named(known, use.block, use.key)...)
	}
	return found
}

func (d *drawer) linkedTo(known scope, l link) []string {
	block, _ := target(l.block)
	return d.named(known, block, l.key)
}

// named returns the IDs of the instances of a block that a reference names: the
// one of its key when it is known, or all of them.
func (d *drawer) named(known scope, block string, key hcl.Expression) []string {
	current, ok := d.nodes[block]
	if !ok {
		// It is each or count.
		return nil
	}
	switch root, _, _ := strings.Cut(block, "."); root {
	case "var":
		return d.given[block]
	case "local":
		found, ok := d.locals[block]
		if !ok {
			found = d.origins(d.known, current)
			d.locals[block] = found
		}
		return found
	}
	instances, _ := current.repetition.instances(d.known)
	var all []string
	for _, one := range instances {
		all = append(all, d.prefix+block+one.suffix)
	}
	if key != nil {
		if value, ok := known.keyOf(key); ok {
			suffix, diags := current.repetition.suffix(value, key)
			if one := d.prefix + block + suffix; !diags.HasErrors() && slices.Contains(all, one) {
				return []string{one}
			}
		}
	}
	return all
}
