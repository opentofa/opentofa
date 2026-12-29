// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
)

// lifecycleHeader is the block of a resource that tells what tofa does with its
// changes.
var lifecycleHeader = hcl.BlockHeaderSchema{Type: "lifecycle"}

// Ignored tells which arguments of a resource are only used to create its object.
type Ignored struct {
	// All tells that every argument is.
	All bool
	// Arguments are the names of the arguments, with the part of their value when
	// only that one is ignored.
	Arguments []hcl.Traversal
	Range     hcl.Range
}

// decodeLifecycle reads the lifecycle blocks of a resource, nil when nothing is
// ignored.
func decodeLifecycle(blocks hcl.Blocks) (*Ignored, hcl.Diagnostics) {
	if len(blocks) == 0 {
		return nil, nil
	}
	if len(blocks) > 1 {
		return nil, hcl.Diagnostics{duplicate("The lifecycle of this resource", blocks[1].DefRange, blocks[0].DefRange)}
	}
	unsupported := func(name string, subject hcl.Range) *hcl.Diagnostic {
		return &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unsupported setting",
			Detail:   fmt.Sprintf("The lifecycle of a resource only has ignore_changes: tofa does not have %s.", name),
			Subject:  &subject,
		}
	}
	content, remain, diags := blocks[0].Body.PartialContent(&hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "ignore_changes"}},
		Blocks:     []hcl.BlockHeaderSchema{{Type: "precondition"}, {Type: "postcondition"}},
	})
	for _, block := range content.Blocks {
		diags = append(diags, unsupported(block.Type, block.DefRange))
	}
	others, otherDiags := remain.JustAttributes()
	diags = append(diags, otherDiags...)
	for _, other := range inFileOrder(others) {
		diags = append(diags, unsupported(other.Name, other.NameRange))
	}
	attribute, ok := content.Attributes["ignore_changes"]
	if !ok || diags.HasErrors() {
		return nil, diags
	}
	ignored := &Ignored{Range: attribute.Range}
	if hcl.ExprAsKeyword(attribute.Expr) == "all" {
		ignored.All = true
		return ignored, diags
	}
	const expected = `This is a list of names of arguments, without quotes, such as [content, mode], or the word all. It has no variable and no other expression.`
	items, listDiags := hcl.ExprList(attribute.Expr)
	if listDiags.HasErrors() {
		return nil, append(diags, wrongIgnored(expected, attribute.Expr.Range()))
	}
	seen := map[string]bool{}
	for _, item := range items {
		argument, itemDiags := hcl.AbsTraversalForExpr(item)
		if itemDiags.HasErrors() {
			diags = append(diags, wrongIgnored(expected, item.Range()))
			continue
		}
		text := traversalText(argument)
		if seen[text] {
			diags = append(diags, wrongIgnored("This argument is already in the list.", item.Range()))
			continue
		}
		seen[text] = true
		ignored.Arguments = append(ignored.Arguments, argument)
	}
	if len(items) == 0 {
		return nil, diags
	}
	return ignored, diags
}

func wrongIgnored(detail string, subject hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid ignore_changes", Detail: detail, Subject: &subject}
}

// WrongArgument reports an argument that cannot be ignored.
func WrongArgument(argument hcl.Traversal, detail string) *hcl.Diagnostic {
	if argument.RootName() == "all" {
		detail += " To ignore every argument, write ignore_changes = all, without brackets."
	}
	return wrongIgnored(detail, argument.SourceRange())
}

// keptParts returns the parts of the object of a provider that are ignored.
func keptParts(resource *Resource, schema *provider.Schema) (provider.Ignored, hcl.Diagnostics) {
	var keeps provider.Ignored
	if resource.Ignored == nil {
		return keeps, nil
	}
	keeps.All = resource.Ignored.All
	var diags hcl.Diagnostics
	for _, argument := range resource.Ignored.Arguments {
		path, computed, err := schema.Path(argument)
		switch {
		case err != nil:
			diags = append(diags, WrongArgument(argument, fmt.Sprintf("In a resource %q, %s.", resource.Type, err)))
		case computed:
			subject := argument.SourceRange()
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagWarning,
				Summary:  "Useless ignore_changes",
				Detail:   fmt.Sprintf("Only the provider gives a value to %s: ignoring its changes has no effect.", provider.PathText(path)),
				Subject:  &subject,
			})
		default:
			keeps.Paths = append(keeps.Paths, path)
		}
	}
	return keeps, diags
}

func inFileOrder(attributes hcl.Attributes) []*hcl.Attribute {
	var list []*hcl.Attribute
	for _, attribute := range attributes {
		list = append(list, attribute)
	}
	slices.SortFunc(list, func(a, b *hcl.Attribute) int { return a.Range.Start.Byte - b.Range.Start.Byte })
	return list
}

// traversalText writes a reference in one way: a.b is also a["b"].
func traversalText(reference hcl.Traversal) string {
	path := cty.GetAttrPath(reference.RootName())
	for _, step := range reference[1:] {
		switch step := step.(type) {
		case hcl.TraverseAttr:
			path = path.IndexString(step.Name)
		case hcl.TraverseIndex:
			path = path.Index(step.Key)
		}
	}
	return provider.PathText(path)
}

// noLifecycle refuses the lifecycle of a block that is not a resource.
func noLifecycle(block *hcl.Block) hcl.Diagnostics {
	content, _, _ := block.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{lifecycleHeader}})
	if len(content.Blocks) == 0 {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Unsupported block",
		Detail:   fmt.Sprintf("Only a resource has a lifecycle, not a block %q.", block.Type),
		Subject:  &content.Blocks[0].DefRange,
	}}
}
