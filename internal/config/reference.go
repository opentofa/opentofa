// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// link is a reference to a block or to one of its instances, whose value is
// not used.
type link struct {
	block hcl.Traversal
	// key is nil for the whole block.
	key hcl.Expression
	rng hcl.Range
}

// linkOf reads an expression such as file.motd, file.motd["key"] or
// action.command.reload.
func linkOf(expr hcl.Expression) (link, bool) {
	l := link{rng: expr.Range()}
	switch expr := expr.(type) {
	case *hclsyntax.ScopeTraversalExpr:
		l.block = expr.Traversal
		if n := len(expr.Traversal) - 1; n == lengthOf(expr.Traversal) {
			index, ok := expr.Traversal[n].(hcl.TraverseIndex)
			if !ok {
				return l, false
			}
			l.block, l.key = expr.Traversal[:n], hcl.StaticExpr(index.Key, index.SrcRange)
		}
	case *hclsyntax.IndexExpr:
		collection, ok := expr.Collection.(*hclsyntax.ScopeTraversalExpr)
		if !ok {
			return l, false
		}
		l.block, l.key = collection.Traversal, expr.Key
	default:
		return l, false
	}
	_, ok := target(l.block)
	return l, ok && len(l.block) == lengthOf(l.block)
}

// lengthOf returns the number of parts of the name of the block that a
// reference starts with.
func lengthOf(reference hcl.Traversal) int {
	if reference.RootName() == actionRoot {
		return 3
	}
	return 2
}

// used is what an expression uses of a block.
type used struct {
	block string
	// key is nil when the whole block is used.
	key hcl.Expression
}

// uses returns the blocks an expression refers to, with the key of the
// instance when it is written next to the reference.
func uses(expr hcl.Expression) []used {
	node, ok := expr.(hclsyntax.Node)
	if !ok {
		return nil
	}
	walker := &useWalker{keys: map[*hclsyntax.ScopeTraversalExpr]hcl.Expression{}}
	for _, reference := range expr.Variables() {
		walker.references = append(walker.references, reference.SourceRange())
	}
	_ = hclsyntax.Walk(node, walker)
	return walker.found
}

type useWalker struct {
	// references are those that do not name something local to the expression,
	// such as the variable of a for.
	references []hcl.Range
	keys       map[*hclsyntax.ScopeTraversalExpr]hcl.Expression
	found      []used
}

func (w *useWalker) Enter(node hclsyntax.Node) hcl.Diagnostics {
	switch node := node.(type) {
	case *hclsyntax.IndexExpr:
		if collection, ok := node.Collection.(*hclsyntax.ScopeTraversalExpr); ok && len(collection.Traversal) == 2 {
			w.keys[collection] = node.Key
		}
	case *hclsyntax.ScopeTraversalExpr:
		block, ok := target(node.Traversal)
		if !ok || !slices.Contains(w.references, node.Traversal.SourceRange()) {
			return nil
		}
		key := w.keys[node]
		if len(node.Traversal) > 2 {
			if index, ok := node.Traversal[2].(hcl.TraverseIndex); ok {
				key = hcl.StaticExpr(index.Key, index.SrcRange)
			}
		}
		w.found = append(w.found, used{block: block, key: key})
	}
	return nil
}

func (*useWalker) Exit(hclsyntax.Node) hcl.Diagnostics { return nil }

// keyOf evaluates the key of a reference. It is not ok when the key depends on
// something local to its expression.
func (s scope) keyOf(key hcl.Expression) (cty.Value, bool) {
	value, diags := s.of(key)
	return value, !diags.HasErrors()
}
