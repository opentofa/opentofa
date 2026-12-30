// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2"

	modules "github.com/opentofa/opentofa/internal/module"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Requirements are the published providers that a configuration needs.
type Requirements struct {
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	List  []registry.Requirement
	// Trusted tells whose signature is accepted for the releases of GitHub.
	Trusted []modules.Trust
	// Root is the configuration itself, with the modules that it calls.
	Root *Needs
}

// Needs is what a configuration, or a module, declares for its providers.
type Needs struct {
	// Sources are the providers, sorted by name.
	Sources []*Source
	// Calls are the modules that it calls, by name. One that is called twice is there
	// twice.
	Calls map[string]*Needs
}

// ReadRequirements reads the published providers of a configuration and of the
// modules that it calls, the remote ones included, which it opens: those that are installed when no way to open
// them is given. The stack is
// the one of a unit, nil for another configuration. It resolves no reference and
// starts no provider. The result is never nil: its files give the source of the
// diagnostics.
func ReadRequirements(dir string, stack *Stack, remote Modules) (*Requirements, hcl.Diagnostics) {
	files := newReader()
	if stack != nil {
		files.trusted = trustedBy(stack.trust)
	}
	return readRequirements(files, dir, remote)
}

// Sources returns all the providers, those of the modules included, each one once.
func (r *Requirements) Sources() []*Source {
	var all []*Source
	known, seen := map[string]bool{}, map[*Needs]bool{}
	var add func(needs *Needs)
	add = func(needs *Needs) {
		if seen[needs] {
			return
		}
		seen[needs] = true
		for _, one := range needs.Sources {
			if !known[one.ID()] {
				known[one.ID()] = true
				all = append(all, one)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(needs.Calls)) {
			add(needs.Calls[name])
		}
	}
	add(r.Root)
	return all
}

func readRequirements(parser *reader, dir string, remote Modules) (*Requirements, hcl.Diagnostics) {
	if remote != nil {
		parser.modules = remote
	}
	required := &Requirements{Files: parser.Files()}
	root, diags := required.add(parser, dir, nil, map[string]*Needs{})
	required.Root, required.Trusted = root, parser.trusted
	return required, diags
}

func (r *Requirements) add(parser *reader, dir string, call *hcl.Range, seen map[string]*Needs) (*Needs, hcl.Diagnostics) {
	if known := seen[absolute(dir)]; known != nil {
		return known, nil
	}
	needs := &Needs{Calls: map[string]*Needs{}}
	seen[absolute(dir)] = needs
	config, diags := read(parser, dir)
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil {
			diagnostic.Subject = call
		}
	}
	if diags.HasErrors() {
		return needs, diags
	}
	if call == nil {
		parser.begin(dir, config.trust)
	}
	for _, name := range slices.Sorted(maps.Keys(config.Providers)) {
		source := config.Providers[name]
		needs.Sources = append(needs.Sources, source)
		if source.Published != nil {
			r.List = append(r.List, registry.Requirement{Address: *source.Published, Constraint: source.Constraint, From: source.Range.String(), OnMachine: config.runsOnMachine(name)})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(config.Modules)) {
		module := config.Modules[name]
		inner, enterDiags := parser.enter(dir, module)
		if diags = append(diags, enterDiags...); !enterDiags.HasErrors() {
			called, callDiags := r.add(parser, inner, &module.source, seen)
			needs.Calls[name], diags = called, append(diags, callDiags...)
		}
	}
	return needs, diags
}
