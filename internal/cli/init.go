// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// registryTransport reaches the registries, the usual one when it is nil. The
// tests have their own.
var registryTransport http.RoundTripper

// initialize installs the published providers of the configuration of a
// directory. No other command downloads them.
func initialize(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("init")
	upgrade := flags.Bool("upgrade", false)
	var unsigned []registry.Address
	flags.Func("allow-unsigned", func(text string) error {
		address, err := registry.ParseAddress(text)
		unsigned = append(unsigned, address)
		return err
	})
	migrate := flags.Bool("migrate-state", false)
	path := flags.String("plan")
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if flags.isGiven("plan") {
		return installPlan(from, *path, *upgrade, *migrate, unsigned, stdout, stderr)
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
		return install(from, *upgrade, unsigned, nil, stdout, stderr)
	})
}

// installPlan installs the providers of a saved plan.
func installPlan(from source, path string, upgrade, migrate bool, unsigned []registry.Address, stdout, stderr io.Writer) int {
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
	return install(from, false, unsigned, saved, stdout, stderr)
}

// install installs the published providers of a configuration, or of a saved plan.
func install(from source, upgrade bool, unsigned []registry.Address, saved *plan.Saved, stdout, stderr io.Writer) int {
	required, dir, code := requirements(&from, saved, stderr)
	if code != ExitOK {
		return code
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cache, err := registry.CacheDir(registry.Providers)
	if err != nil {
		return failure(stderr, err)
	}
	// An interruption removes what is half downloaded.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	installer := &registry.Installer{
		Cache: cache, Platform: registry.ThisPlatform, Upgrade: upgrade, Unsigned: unsigned, Transport: registryTransport,
		Say: func(text string) { _ = printTo(stdout, text+"\n") },
	}
	err = registry.Update(ctx, from.dir, func(locked *registry.Locked) (err error) {
		locked.Providers, err = installer.Install(ctx, required.List, locked.Providers)
		return err
	})
	if err != nil {
		return failure(stderr, err)
	}
	if len(required.List) == 0 {
		return printTo(stdout, "The configuration has no published provider to install.\n")
	}
	if dir != "" {
		return ExitOK
	}
	return printTo(stdout, "The versions are in "+registry.LockFile+": commit this file.\n")
}

// requirements returns the published providers of a configuration, or of a saved
// plan. The versions of a plan are not those of the lock file next to the
// configuration: they go to a temporary directory, which is to be deleted.
func requirements(from *source, saved *plan.Saved, stderr io.Writer) (required *config.Requirements, temporary string, code int) {
	var diags hcl.Diagnostics
	if saved != nil {
		var err error
		if temporary, err = os.MkdirTemp("", "tofa-init-*"); err == nil {
			err = saved.Locks.Write(temporary)
		}
		if err != nil {
			_ = os.RemoveAll(temporary)
			return nil, "", failure(stderr, err)
		}
		from.dir = temporary
		required, diags = saved.Configuration.Requirements()
	} else {
		required, diags = config.ReadRequirements(from.dir)
	}
	code = report(stderr, &config.Config{Files: required.Files}, diags)
	if code != ExitOK {
		_ = os.RemoveAll(temporary)
	}
	return required, temporary, code
}
