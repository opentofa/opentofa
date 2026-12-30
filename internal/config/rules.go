// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

// Rules are the constants of the lifecycle of a resource. They count for all that its
// block made, even for an instance that it no longer declares.
type Rules struct {
	// PreventDestroy tells to refuse a plan that deletes the object.
	PreventDestroy bool
	// Spared tells that the object is left as it is instead of being deleted.
	Spared bool
	// CreateFirst tells to make the new object of a replacement before the former one is
	// deleted.
	CreateFirst bool
}

// BlockRules holds the rules of all the resources that the files declare, those of the
// modules included, also when a count or a for_each leaves no instance.
type BlockRules struct {
	// blocks holds them by address without any key.
	blocks map[string]BlockRule
	// removed holds those of the removed blocks, and modules where the modules are
	// called, by address without any key too.
	removed map[string]BlockRule
	modules map[string]*hcl.Range
	// unread holds why a module cannot be read, by start of address.
	unread map[string]hcl.Diagnostics
}

// BlockRule is the rules of a resource, and where it is declared.
type BlockRule struct {
	Rules
	Range hcl.Range
}

// BlockRules reads the rules of all the resources.
func (c *Config) BlockRules() *BlockRules {
	all := &BlockRules{blocks: map[string]BlockRule{}, removed: map[string]BlockRule{}, modules: map[string]*hcl.Range{}, unread: map[string]hcl.Diagnostics{}}
	all.add(c.parser, c.dir, "", nil)
	return all
}

func (b *BlockRules) add(files *reader, dir, prefix string, callers []string) {
	module, diags := read(files, dir)
	if diags.HasErrors() {
		b.unread[prefix] = diags
		return
	}
	for address, resource := range module.Resources {
		b.blocks[prefix+address] = BlockRule{Rules: resource.Rules, Range: resource.Range}
	}
	for address, rule := range module.removed {
		b.removed[prefix+address] = rule
	}
	callers = append(slices.Clone(callers), absolute(dir))
	for _, name := range slices.Sorted(maps.Keys(module.Modules)) {
		call := module.Modules[name]
		b.modules[prefix+call.Address()] = &call.Range
		inside := prefix + call.Address() + "."
		inner, diags := files.enter(dir, call)
		if diags.HasErrors() {
			b.unread[inside] = diags
		} else if !slices.Contains(callers, absolute(inner)) {
			b.add(files, inner, inside, callers)
		}
	}
}

// Of returns the rules of the block that made what has an address, or of the removed block
// that names it, false when the files have neither. The diagnostics tell that a module that may have it cannot be read.
func (b *BlockRules) Of(address string) (BlockRule, bool, hcl.Diagnostics) {
	address = withoutKeys(address)
	if rule, ok := b.removal(address); ok {
		return rule, true, nil
	}
	for prefix, diags := range b.unread {
		if strings.HasPrefix(address, prefix) {
			return BlockRule{}, false, diags
		}
	}
	rule, ok := b.blocks[address]
	return rule, ok, nil
}

// BlockOf returns the name of the block of a host, given the one of an instance.
func BlockOf(host string) string { return withoutKeys(host) }

// withoutKeys returns the address of a block, given the one of its instance.
func withoutKeys(address string) string {
	var text strings.Builder
	for {
		before, after, found := strings.Cut(address, "[")
		text.WriteString(before)
		if !found {
			return text.String()
		}
		// A key may hold brackets.
		if quoted, err := strconv.QuotedPrefix(after); err == nil {
			after = after[len(quoted):]
		}
		_, address, _ = strings.Cut(after, "]")
	}
}
