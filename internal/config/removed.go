// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

// removedRoot is the type of the blocks that tell what to do with the objects of a
// resource, or of a module, that is no longer declared.
const removedRoot = "removed"

var removedSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "from", Required: true}},
	Blocks:     []hcl.BlockHeaderSchema{lifecycleHeader},
}

func (c *Config) decodeRemoved(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(removedSchema)
	if diags.HasErrors() {
		return diags
	}
	from, ok := blockAddress(content.Attributes["from"].Expr)
	if !ok {
		return invalid(content.Attributes["from"].Expr, "This is the address of a resource or of a module, without quotes nor keys, such as file.motd, module.web or module.web.file.motd. All its instances are removed.")
	}
	if len(content.Blocks) != 1 {
		return hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Missing lifecycle",
			Detail:   "A removed block has one lifecycle block, which only has destroy: false leaves the objects as they are, and true deletes them.",
			Subject:  block.DefRange.Ptr(),
		}}
	}
	settings, diags := content.Blocks[0].Body.Content(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "destroy", Required: true}}})
	if diags.HasErrors() {
		return diags
	}
	destroy, diags := constantBool(settings.Attributes["destroy"])
	if diags.HasErrors() {
		return diags
	}
	if previous, ok := c.removed[from]; ok {
		return hcl.Diagnostics{duplicate("The removal of "+from, block.DefRange, previous.Range)}
	}
	c.removed[from] = BlockRule{Rules: Rules{Spared: !destroy}, Range: block.DefRange}
	return nil
}

// blockAddress reads the address of a resource or of a module, without any key.
func blockAddress(expr hcl.Expression) (string, bool) {
	reference, diags := hcl.AbsTraversalForExpr(expr)
	if diags.HasErrors() {
		return "", false
	}
	names := []string{reference.RootName()}
	for _, step := range reference[1:] {
		name, ok := step.(hcl.TraverseAttr)
		if !ok {
			return "", false
		}
		names = append(names, name.Name)
	}
	rest := names
	for len(rest) >= 2 && rest[0] == "module" {
		rest = rest[2:]
	}
	if len(rest) != 0 && (len(rest) != 2 || reserved[rest[0]]) {
		return "", false
	}
	return strings.Join(names, "."), true
}

// StillDeclared refuses the removed blocks of what the files still declare.
func (b *BlockRules) StillDeclared() hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, from := range slices.Sorted(maps.Keys(b.removed)) {
		declared := b.modules[from]
		if declared == nil {
			if block, ok := b.blocks[from]; ok {
				declared = &block.Range
			}
		}
		if declared != nil {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Still declared",
				Detail:   fmt.Sprintf("%s is declared at %s: remove either this declaration or the removed block.", from, declared),
				Subject:  b.removed[from].Range.Ptr(),
			})
		}
	}
	return diags
}

// removal returns the rules of the removed block that names a resource or, else, the
// closest module that has it.
func (b *BlockRules) removal(address string) (BlockRule, bool) {
	for {
		if rule, ok := b.removed[address]; ok {
			return rule, true
		}
		end := strings.LastIndex(address, ".")
		if end < 0 {
			return BlockRule{}, false
		}
		address = address[:end]
	}
}
