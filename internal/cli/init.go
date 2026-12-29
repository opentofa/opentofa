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
	flags := newFlags("init")
	upgrade := flags.Bool("upgrade", false)
	var unsigned []string
	flags.Func("allow-unsigned", func(text string) error {
		unsigned = append(unsigned, text)
		_, err := registry.ParseAddress(text)
		if _, nameErr := module.ParseName(text); err != nil && nameErr != nil {
			return fmt.Errorf("%w, nor the name of a repository of modules, such as github.com/org/modules", err)
		}
		return nil
	})
	var machines []registry.Platform
	flags.Func("platform", func(text string) error {
		platform, err := registry.ParsePlatform(text)
		machines = append(machines, platform)
		return err
	})
	migrate := flags.Bool("migrate-state", false)
	path := flags.String("plan")
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if flags.isGiven("plan") {
		return installPlan(from, *path, *upgrade, *migrate, unsigned, machines, stdout, stderr)
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "init has no -var: it needs no value")
	}
	// Several units can have the same configuration.
	done := map[string]bool{}
	return eachUnit(from, false, stdout, stderr, func(from source) int {
		if *migrate {
			if code := migrateState(from, stdout, stderr); code != ExitOK {
				return code
			}
		}
		if done[from.dir] {
			return printTo(stdout, "Same configuration as a former unit.\n")
		}
		done[from.dir] = true
		return install(from, *upgrade, unsigned, machines, nil, stdout, stderr)
	})
}

// installPlan installs the providers of a saved plan.
func installPlan(from source, path string, upgrade, migrate bool, unsigned []string, machines []registry.Platform, stdout, stderr io.Writer) int {
	if upgrade {
		return usageError(stderr, "a saved plan has its own versions: init takes no -upgrade with it")
	}
	if migrate {
		return usageError(stderr, "a saved plan has its own place for the state: init takes no -migrate-state with it")
	}
	saved, _, err := readTrustedPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	return install(from, false, unsigned, machines, saved, stdout, stderr)
}

// install installs the published providers and the remote modules of a
// configuration, or the providers of a saved plan, which holds its modules.
// Those that run on a machine are installed for the platforms of the machines too.
func install(from source, upgrade bool, unsigned []string, machines []registry.Platform, saved *plan.Saved, stdout, stderr io.Writer) int {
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
	// An interruption removes what is half downloaded.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	say := func(text string) { _ = printTo(stdout, text+"\n") }
	installed, onMachine := 0, false
	err = registry.Update(ctx, dir, func(locked *registry.Locked) (err error) {
		remote := module.NewInstaller(ctx, locked.Modules, say)
		remote.Upgrade, remote.Unsigned = upgrade, repositories(unsigned)
		required, diags := read(remote)
		if report(stderr, &config.Config{Files: required.Files}, diags) != ExitOK {
			return errReported
		}
		installer := &registry.Installer{Cache: cache, Platform: registry.ThisPlatform, Machines: machines, Upgrade: upgrade, Transport: registryTransport, Say: say}
		if installer.Unsigned, err = providers(unsigned, remote, required.List); err != nil {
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
	case installed == 0:
		return printTo(stdout, "The configuration has no published provider and no remote module to install.\n")
	}
	if len(machines) > 0 && !onMachine {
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
		if err == nil && slices.ContainsFunc(required, func(one registry.Requirement) bool { return one.Address == address }) {
			found = append(found, address)
			continue
		}
		if name, err := module.ParseName(text); err != nil || !remote.Uses(name) {
			return nil, fmt.Errorf("the configuration does not use %s, which -allow-unsigned names", text)
		}
	}
	return found, nil
}
