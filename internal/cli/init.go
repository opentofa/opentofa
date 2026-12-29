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

	"github.com/opentofa/opentofa/internal/config"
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
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "init has no -var: it needs no value")
	}
	if *migrate {
		if code := migrateState(from, stdout, stderr); code != ExitOK {
			return code
		}
	}
	required, diags := config.ReadRequirements(from.dir)
	if code := report(stderr, &config.Config{Files: required.Files}, diags); code != ExitOK {
		return code
	}
	cache, err := registry.CacheDir()
	if err != nil {
		return failure(stderr, err)
	}
	// An interruption removes what is half downloaded.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	installer := &registry.Installer{
		Dir: from.dir, Cache: cache, Platform: registry.ThisPlatform, Upgrade: *upgrade, Unsigned: unsigned, Transport: registryTransport,
		Say: func(text string) { _ = printTo(stdout, text+"\n") },
	}
	if err := installer.Install(ctx, required.List); err != nil {
		return failure(stderr, err)
	}
	if len(required.List) == 0 {
		return printTo(stdout, "The configuration has no published provider to install.\n")
	}
	return printTo(stdout, "The versions are in "+registry.LockFile+": commit this file.\n")
}
