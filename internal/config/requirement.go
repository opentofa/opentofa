// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Requirements are the published providers that a configuration needs.
type Requirements struct {
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	List  []registry.Requirement
}

// ReadRequirements reads the published providers of a configuration and of the
// modules that it calls. It resolves no reference and starts no provider. The
// result is never nil: its files give the source of the diagnostics.
func ReadRequirements(dir string) (*Requirements, hcl.Diagnostics) {
	return readRequirements(newReader(), dir)
}

func readRequirements(parser *reader, dir string) (*Requirements, hcl.Diagnostics) {
	required := &Requirements{Files: parser.Files()}
	return required, required.add(parser, dir, nil, map[string]bool{})
}

func (r *Requirements) add(parser *reader, dir string, call *hcl.Range, seen map[string]bool) hcl.Diagnostics {
	if seen[absolute(dir)] {
		return nil
	}
	seen[absolute(dir)] = true
	config, diags := read(parser, dir)
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil {
			diagnostic.Subject = call
		}
	}
	if diags.HasErrors() {
		return diags
	}
	for _, name := range slices.Sorted(maps.Keys(config.Providers)) {
		if source := config.Providers[name]; source.Published != nil {
			r.List = append(r.List, registry.Requirement{Address: *source.Published, Constraint: source.Constraint, From: source.Range.String()})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(config.Modules)) {
		module := config.Modules[name]
		diags = append(diags, r.add(parser, filepath.Join(dir, module.Source), &module.source, seen)...)
	}
	return diags
}
