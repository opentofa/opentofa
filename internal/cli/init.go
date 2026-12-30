// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/module"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// registryTransport reaches the registries, the usual one when it is nil. The
// tests have their own.
var registryTransport http.RoundTripper

// errReported tells that the mistakes were already shown.
var errReported = errors.New("the configuration has mistakes")

// initialize installs the published providers and the remote modules of the
// configuration of a directory. No other command downloads them.
func initialize(args []string, stdout, stderr io.Writer) int {
	var asked installation
	flags := newFlags("init")
	flags.BoolVar(&asked.upgrade, "upgrade")
	flags.Func("allow-unsigned", func(text string) error {
		asked.unsigned = append(asked.unsigned, text)
		_, err := registry.ParseAddress(text)
		if _, nameErr := module.ParseName(text); err != nil && nameErr != nil {
			return fmt.Errorf("%w, nor the name of a repository of modules, such as github.com/org/modules", err)
		}
		return nil
	})
	flags.Func("platform", func(text string) error {
		platform, err := registry.ParsePlatform(text)
		asked.machines = append(asked.machines, platform)
		return err
	})
	flags.BoolVar(&asked.migrate, "migrate-state")
	path := flags.String("plan")
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	if flags.isGiven("plan") {
		return asked.installPlan(from, *path, stdout, stderr)
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "init has no -var: it needs no value")
	}
	return asked.each(from, stdout, stderr)
}

// getModules installs the remote modules of a configuration, and leaves its providers.
func getModules(args []string, stdout, stderr io.Writer) int {
	asked := installation{onlyModules: true}
	flags := newFlags("get")
	flags.BoolVar(&asked.upgrade, "update")
	flags.Func("allow-unsigned", func(text string) error {
		asked.unsigned = append(asked.unsigned, text)
		_, err := module.ParseName(text)
		return err
	})
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "get has no -var: it needs no value")
	}
	return asked.each(from, stdout, stderr)
}

// installation is what to install, and how.
type installation struct {
	upgrade bool
	// migrate moves the state first.
	migrate bool
	// unsigned are the names of what is accepted without a signature.
	unsigned []string
	// machines are the other platforms of the providers that run on a machine.
	machines    []registry.Platform
	onlyModules bool
	// cache is another directory for the providers, which are then installed alone, for
	// some platforms, and done tells what is done with them. Only some of them are, if
	// there are names.
	cache     string
	done      string
	platforms []registry.Platform
	only      []registry.Address
}

// each installs what a configuration, or each unit of a stack, needs.
func (a *installation) each(from source, stdout, stderr io.Writer) int {
	// Several units can have the same configuration.
	done := map[string]bool{}
	return eachUnit(from, stdout, stderr, func(from source) int {
		if a.migrate {
			if code := migrateState(from, stdout, stderr); code != ExitOK {
				return code
			}
		}
		if done[from.dir] {
			return printTo(stdout, "Same configuration as a former unit.\n")
		}
		done[from.dir] = true
		return a.install(from, nil, stdout, stderr)
	})
}

// installPlan installs the providers of a saved plan, or of those of the units of a stack.
func (a *installation) installPlan(from source, path string, stdout, stderr io.Writer) int {
	if a.upgrade {
		return usageError(stderr, "a saved plan has its own versions: init takes no -upgrade with it")
	}
	if a.migrate {
		return usageError(stderr, "a saved plan has its own place for the state: init takes no -migrate-state with it")
	}
	saved, stack, _, err := readTrustedPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	if stack == nil {
		return a.install(from, saved, stdout, stderr)
	}
	for i, unit := range stack.Units {
		if code := printTo(stdout, titleOf(stdout, i, unit)); code != ExitOK {
			return code
		}
		if unit.Plan == nil {
			if code := printTo(stdout, "It has no plan to install anything for.\n"); code != ExitOK {
				return code
			}
		} else if code := a.install(from, unit.Plan, stdout, stderr); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// install installs the published providers and the remote modules of a
// configuration, or the providers of a saved plan, which holds its modules.
// Those that run on a machine are installed for the platforms of the machines too.
func (a *installation) install(from source, saved *plan.Saved, stdout, stderr io.Writer) int {
	read := func(remote config.Modules) (*config.Requirements, hcl.Diagnostics) {
		return config.ReadRequirements(from.dir, from.stack, remote)
	}
	dir := from.dir
	if saved != nil {
		// The versions of a plan are not those of the lock file next to the
		// configuration.
		var err error
		if dir, err = os.MkdirTemp("", "tofa-init-*"); err != nil {
			return failure(stderr, err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if err := saved.Locks.Write(dir); err != nil {
			return failure(stderr, err)
		}
		read = func(config.Modules) (*config.Requirements, hcl.Diagnostics) {
			return saved.Configuration.Requirements()
		}
	}
	cache, err := registry.CacheDir(registry.Providers)
	if err != nil {
		return failure(stderr, err)
	}
	tokens, err := registryTokens()
	if err != nil {
		return failure(stderr, err)
	}
	// An interruption removes what is half downloaded.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	say := func(text string) { _ = printTo(stdout, text+"\n") }
	installed, onMachine := 0, false
	err = registry.Update(ctx, dir, func(locked *registry.Locked) (err error) {
		remote := module.NewInstaller(ctx, locked.Modules, say)
		remote.Upgrade, remote.Unsigned = a.upgrade, repositories(a.unsigned)
		required, diags := read(remote)
		if report(stderr, &config.Config{Files: required.Files}, diags) != ExitOK {
			return errReported
		}
		if a.onlyModules {
			if _, err := providers(a.unsigned, remote, nil); err != nil {
				return err
			}
			locked.Modules = remote.Locks()
			installed = len(locked.Modules)
			return nil
		}
		var publishers registry.Publishers
		if saved == nil {
			// A saved plan has the hashes of what was checked, not the keys.
			publishers = module.Publishers(required.Trusted)
		}
		if a.cache != "" {
			// The remote modules must be installed: they can need providers.
			locked.Providers, err = a.installEach(ctx, required.List, locked.Providers, tokens, publishers, say)
			installed = len(required.List)
			return err
		}
		installer := &registry.Installer{Cache: cache, Platform: registry.ThisPlatform, Machines: a.machines, Upgrade: a.upgrade, Transport: registryTransport, Tokens: tokens, Publishers: publishers, Say: say}
		if installer.Unsigned, err = providers(a.unsigned, remote, required.List); err != nil {
			return err
		}
		if locked.Providers, err = installer.Install(ctx, required.List, locked.Providers); err != nil {
			return err
		}
		locked.Modules = remote.Locks()
		onMachine = slices.ContainsFunc(required.List, func(one registry.Requirement) bool { return one.OnMachine })
		installed = len(locked.Providers) + len(locked.Modules)
		return nil
	})
	switch {
	case errors.Is(err, errReported):
		return ExitError
	case err != nil:
		return failure(stderr, err)
	case installed == 0 && a.onlyModules:
		return printTo(stdout, "The configuration has no remote module to install.\n")
	case installed == 0 && a.cache != "":
		return printTo(stdout, "The configuration has no published provider.\n")
	case installed == 0:
		return printTo(stdout, "The configuration has no published provider and no remote module to install.\n")
	}
	if len(a.machines) > 0 && !onMachine {
		if code := printTo(stdout, "No published provider runs on a machine: -platform changed nothing.\n"); code != ExitOK {
			return code
		}
	}
	if saved != nil {
		return ExitOK
	}
	return printTo(stdout, "The versions are in "+registry.LockFile+": commit this file.\n")
}

// repositories returns the names that may be those of repositories.
func repositories(names []string) []string {
	var found []string
	for _, text := range names {
		if name, err := module.ParseName(text); err == nil {
			found = append(found, name)
		}
	}
	return found
}

// providers returns the providers among some names, which are all used.
func providers(names []string, remote *module.Installer, required []registry.Requirement) ([]registry.Address, error) {
	var found []registry.Address
	for _, text := range names {
		address, err := registry.ParseAddress(text)
		before := len(found)
		for _, one := range required {
			if err == nil && address.Covers(one.Address) && !slices.Contains(found, one.Address) {
				found = append(found, one.Address)
			}
		}
		if len(found) > before {
			continue
		}
		if name, err := module.ParseName(text); err != nil || !remote.Uses(name) {
			return nil, fmt.Errorf("the configuration does not use %s, which -allow-unsigned names", text)
		}
	}
	return found, nil
}
