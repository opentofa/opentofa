// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// Trigger is an element of replace_triggered_by: a change of what it names replaces the
// object of the resource.
type Trigger struct {
	// Resources are the instances that it names.
	Resources []*Resource
	// Attribute is the part of them that counts, empty for all.
	Attribute hcl.Traversal
	Range     hcl.Range
}

// trigger is an element of replace_triggered_by, as written.
type trigger struct {
	link
	attribute hcl.Traversal
}

func decodeTriggers(list hcl.Expression) (triggers []trigger, diags hcl.Diagnostics) {
	items, diags := hcl.ExprList(list)
	for _, item := range items {
		one, ok := triggerOf(item)
		if !ok || reserved[one.block.RootName()] {
			diags = append(diags, invalid(item, "This is a list of references to resources, to instances or to their arguments, such as file.conf, file.conf[each.key] or file.conf.content.")...)
			continue
		}
		triggers = append(triggers, one)
	}
	return triggers, diags
}

func triggerOf(expr hcl.Expression) (trigger, bool) {
	one := trigger{link: link{rng: expr.Range()}}
	switch expr := expr.(type) {
	case *hclsyntax.RelativeTraversalExpr:
		// The key of the instance is an expression.
		source, ok := linkOf(expr.Source)
		one.block, one.key, one.attribute = source.block, source.key, expr.Traversal
		return one, ok
	case *hclsyntax.ScopeTraversalExpr:
		if _, ok := target(expr.Traversal); !ok {
			return one, false
		}
		one.block = expr.Traversal
		if n := lengthOf(expr.Traversal); len(expr.Traversal) > n {
			one.block, one.attribute = expr.Traversal[:n], expr.Traversal[n:]
			if index, ok := one.attribute[0].(hcl.TraverseIndex); ok {
				one.key, one.attribute = hcl.StaticExpr(index.Key, index.SrcRange), one.attribute[1:]
			}
		}
		return one, true
	}
	source, ok := linkOf(expr)
	source.rng = one.rng
	one.link = source
	return one, ok
}

// linksOfTriggers returns the blocks that replace_triggered_by names.
func linksOfTriggers(triggers []trigger) []link {
	links := make([]link, len(triggers))
	for i, one := range triggers {
		links[i] = one.link
	}
	return links
}

// setTriggers finds the instances that the triggers of a resource name: it comes after
// them.
func (r *resolver) setTriggers(known scope, resource *Resource) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, one := range resource.triggers {
		block, _ := target(one.block)
		times := r.nodes[block].repetition
		if len(one.attribute) > 0 && one.key == nil && (times.count != nil || times.forEach != nil) {
			diags = append(diags, severalInstances(block, one.rng)...)
			continue
		}
		addresses, linkDiags := r.linked(known, one.link)
		diags = append(diags, linkDiags...)
		found := Trigger{Attribute: one.attribute, Range: one.rng}
		for _, address := range addresses {
			named := r.Resources[address]
			if resource.Provider != nil && named.Provider == nil {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid replace_triggered_by",
					Detail:   resource.Address() + " belongs to a provider, whose changes are planned before the machines are compared: it cannot be replaced for the change of " + address + ", which is on a machine. It can only name the resources of a provider.",
					Subject:  one.rng.Ptr(),
				})
				break
			}
			found.Resources = append(found.Resources, named)
		}
		resource.Dependencies = union(resource.Dependencies, addresses)
		resource.ReplaceTriggers = append(resource.ReplaceTriggers, found)
	}
	return diags
}
