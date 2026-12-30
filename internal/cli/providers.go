// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// showProviders shows which module needs which provider.
func showProviders(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("providers"), args, stderr)
	if !ok {
		return code
	}
	return eachUnit(from, false, stdout, stderr, func(from source) int {
		required, code := needsOf(from, stderr)
		if code != ExitOK {
			return code
		}
		locks, err := registry.ReadLocks(from.dir)
		if err != nil {
			return failure(stderr, err)
		}
		return printTo(stdout, "Providers of the configuration:\n.\n"+harmless(tree(required.Root, locks, "", nil)))
	})
}

// needsOf reads the providers of a configuration. The variables have no part in it.
func needsOf(from source, stderr io.Writer) (*config.Requirements, int) {
	if len(from.inputs) > 0 {
		return nil, usageError(stderr, "the providers do not depend on the variables: there is no -var")
	}
	required, diags := config.ReadRequirements(from.dir, from.stack, nil)
	return required, report(stderr, &config.Config{Files: required.Files}, diags)
}

// tree draws the providers of a configuration, then those of its modules. The callers
// are those that led there: a module that calls itself stops the drawing.
func tree(needs *config.Needs, locks registry.Locks, margin string, callers []*config.Needs) string {
	type branch struct {
		text string
		into *config.Needs
	}
	var branches []branch
	for _, source := range needs.Sources {
		branches = append(branches, branch{text: sourceText(source, locks)})
	}
	for _, name := range slices.Sorted(maps.Keys(needs.Calls)) {
		branches = append(branches, branch{"module." + name, needs.Calls[name]})
	}
	text := ""
	for i, one := range branches {
		line, next := "├── ", "│   "
		if i == len(branches)-1 {
			line, next = "└── ", "    "
		}
		text += margin + line + one.text + "\n"
		if one.into != nil && !slices.Contains(callers, one.into) {
			text += tree(one.into, locks, margin+next, append(slices.Clone(callers), needs))
		}
	}
	return text
}

func sourceText(source *config.Source, locks registry.Locks) string {
	if source.Published == nil {
		return "provider." + source.Name + ": the program " + source.Declared
	}
	text := "provider." + source.Name + ": " + source.Published.String()
	if constraint := source.Constraint.String(); constraint != "" {
		text += " " + constraint
	}
	if lock := locks[source.Published.String()]; lock != nil {
		return text + ", " + lock.Version + " is locked"
	}
	return text + ", not installed"
}

// showSchemas writes what the providers of a configuration manage, as JSON. The option
// -json, which tofu needs, changes nothing.
func showSchemas(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("providers schema")
	flags.Bool("json", false)
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	from, err := one(from)
	if err != nil {
		return failure(stderr, err)
	}
	required, code := needsOf(from, stderr)
	if code != ExitOK {
		return code
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	schemas := map[string]*provider.Description{}
	for _, source := range required.Sources() {
		name := source.Declared
		if source.Published != nil {
			name = source.Published.String()
		}
		running, err := engine.Provider(source)
		if err == nil {
			schemas[name], err = running.Describe()
		}
		if err != nil {
			return failure(stderr, fmt.Errorf("provider.%s: %w", source.Name, err))
		}
	}
	return printJSON(stdout, stderr, struct {
		jsonHeader
		Schemas map[string]*provider.Description `json:"provider_schemas"`
	}{newJSONHeader(), schemas})
}

// lockProviders adds the hashes of the providers for other platforms to the lock file.
func lockProviders(args []string, stdout, stderr io.Writer) int {
	asked := &installation{}
	flags := asked.flags("providers lock")
	from, code, ok := parseAddresses(flags, args, stderr)
	if !ok {
		return code
	}
	for _, text := range flags.Args() {
		address, err := registry.ParseAddress(text)
		if err != nil {
			return usageError(stderr, err.Error())
		}
		asked.only = append(asked.only, address)
	}
	// The cache keeps the providers of this computer only.
	cache, err := os.MkdirTemp("", "tofa-lock-*")
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { _ = os.RemoveAll(cache) }()
	asked.cache, asked.done = cache, "checked"
	return asked.each(from, stdout, stderr)
}

// mirrorProviders installs the providers in a directory, to take them elsewhere.
func mirrorProviders(args []string, stdout, stderr io.Writer) int {
	asked := &installation{}
	flags := asked.flags("providers mirror")
	target, from, code, ok := parseNamed(flags, args, "providers mirror needs the directory that gets the providers", stderr)
	if !ok {
		return code
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return failure(stderr, err)
	}
	asked.cache, asked.done = filepath.Join(target, registry.Providers), "copied"
	if code := asked.each(from, stdout, stderr); code != ExitOK {
		return code
	}
	return printTo(stdout, "To use the copies elsewhere: "+registry.CacheVariable+"="+target+" tofa init\n")
}

// flags returns the options of the commands that get the providers for some platforms.
func (a *installation) flags(name string) *flagSet {
	flags := newFlags(name)
	flags.Func("platform", func(text string) error {
		platform, err := registry.ParsePlatform(text)
		a.platforms = append(a.platforms, platform)
		return err
	})
	flags.Func("allow-unsigned", func(text string) error {
		a.unsigned = append(a.unsigned, text)
		_, err := registry.ParseAddress(text)
		return err
	})
	return flags
}

// installEach installs providers for each platform, this one by default, and returns the
// locks with their hashes. Those of the other providers stay as they are.
func (a *installation) installEach(ctx context.Context, required []registry.Requirement, before registry.Locks, tokens registry.Tokens, publishers registry.Publishers, say func(string)) (registry.Locks, error) {
	for _, address := range a.only {
		if !slices.ContainsFunc(required, func(one registry.Requirement) bool { return address.Covers(one.Address) }) {
			return nil, fmt.Errorf("the configuration does not use %s", address.Short())
		}
	}
	needed := slices.DeleteFunc(slices.Clone(required), func(one registry.Requirement) bool {
		return len(a.only) > 0 && !slices.ContainsFunc(a.only, func(asked registry.Address) bool { return asked.Covers(one.Address) })
	})
	platforms := a.platforms
	if len(platforms) == 0 {
		platforms = []registry.Platform{registry.ThisPlatform}
	}
	after := maps.Clone(before)
	if after == nil {
		after = registry.Locks{}
	}
	installer := &registry.Installer{Cache: a.cache, Transport: registryTransport, Tokens: tokens, Publishers: publishers, Say: func(text string) {
		say(strings.Replace(text, ": installed, ", ": "+a.done+", ", 1))
	}}
	for _, text := range a.unsigned {
		address, err := registry.ParseAddress(text)
		if err != nil {
			return nil, err
		}
		for _, one := range needed {
			if address.Covers(one.Address) {
				installer.Unsigned = append(installer.Unsigned, one.Address)
			}
		}
	}
	for _, installer.Platform = range platforms {
		locks, err := installer.Install(ctx, needed, after)
		if err != nil {
			return nil, err
		}
		maps.Copy(after, locks)
	}
	return after, nil
}
