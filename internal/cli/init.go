// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/module"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/state"
)

// registryTransport reaches the registries, the usual one when it is nil. The
// tests have their own.
var registryTransport http.RoundTripper

// errReported tells that the mistakes were already shown.
var errReported = errors.New("the configuration has mistakes")

// initialize installs the published providers and the remote modules of the
// configuration of a directory. No other command downloads them.
func initialize(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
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
	flags.BoolVar(&asked.agreed, "force-copy")
	flags.BoolVar(&asked.reconfigure, "reconfigure")
	asked.checkPlace = true
	flags.BoolVar(&asked.checkPlace, "backend")
	flags.add([]string{"get"}, not(&asked.keepsModules), true)
	flags.Func("lockfile", func(text string) error {
		if text != "readonly" {
			return errors.New("it is readonly")
		}
		asked.keepsLocks = true
		return nil
	})
	path, module := flags.String("plan"), flags.String("from-module")
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	asked.migrate = asked.migrate || asked.agreed
	switch {
	case asked.keepsLocks && asked.upgrade:
		return usageError(stderr, "-upgrade changes the lock file, and -lockfile=readonly does not: give one of them")
	case *module != "" && flags.isGiven("plan"):
		return usageError(stderr, "init takes either -from-module or -plan")
	case asked.migrate && asked.reconfigure:
		return usageError(stderr, "init takes either -migrate-state, which moves the state, or -reconfigure, which leaves it")
	case !asked.checkPlace && (asked.migrate || asked.reconfigure):
		return usageError(stderr, "-backend=false leaves the state alone: init takes neither -migrate-state nor -reconfigure with it")
	}
	// The answers for the next units stay in the same buffer.
	asked.answers = bufio.NewReader(stdin)
	if *module != "" {
		if err := asked.copyModule(*module, from.dir, stdout); err != nil {
			return failure(stderr, err)
		}
	}
	if flags.isGiven("plan") {
		return asked.installPlan(from, *path, stdout, stderr)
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
	return asked.each(from, stdout, stderr)
}

// installation is what to install, and how.
type installation struct {
	upgrade bool
	// migrate moves the state first, once it is agreed. The answers are those of the user.
	migrate, agreed bool
	answers         io.Reader
	// reconfigure leaves the former state where it is, and checkPlace looks whether the state
	// is where the configuration keeps it.
	reconfigure, checkPlace bool
	// keepsModules uses the remote modules that are installed, and keepsLocks refuses to
	// change the lock file.
	keepsModules, keepsLocks bool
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
		if code := a.placeState(from, stdout, stderr); code != ExitOK {
			return code
		}
		if done[from.dir] {
			return printTo(stdout, "Same configuration as a former unit.\n")
		}
		done[from.dir] = true
		return a.install(from, nil, stdout, stderr)
	})
}

// copyModule starts a configuration with a copy of a module, which is then no longer tied to
// it. The directory must have no configuration, and none of its files is replaced.
func (a *installation) copyModule(text, dir string, stdout io.Writer) error {
	if paths, err := filepath.Glob(filepath.Join(dir, "*"+config.Extension)); err != nil || len(paths) > 0 {
		return errors.Join(err, fmt.Errorf("-from-module starts a new configuration, and %s already has one", dir))
	}
	if isDirectory(text) {
		if err := module.CopyFiles(text, dir); err != nil {
			return err
		}
		return printTold(stdout, "Copied from "+text+".\n")
	}
	source, err := module.ParseSource(text, "")
	if err != nil {
		return fmt.Errorf("%s is neither a directory nor a remote module: %w", text, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	remote := module.NewInstaller(ctx, nil, func(text string) { progress(stdout, text+"\n") })
	remote.Unsigned = repositories(a.unsigned)
	// No configuration tells yet which keys to trust.
	tree, err := remote.Open(source, nil)
	if err != nil {
		return err
	}
	a.unsigned = slices.DeleteFunc(a.unsigned, func(text string) bool {
		// What the configuration uses must be named again.
		name, err := module.ParseName(text)
		return err == nil && remote.Uses(name)
	})
	if err := tree.Copy(source.Dir, dir); err != nil {
		return err
	}
	return printTold(stdout, "Copied from "+harmless(tree.Root)+".\n")
}

// printTold is printTo for what returns an error.
func printTold(stdout io.Writer, text string) error {
	if printTo(stdout, text) != ExitOK {
		return errors.New("the output cannot be written")
	}
	return nil
}

// placeState has the state of a configuration, or of a unit, where the configuration keeps it.
func (a *installation) placeState(from source, stdout, stderr io.Writer) int {
	if a.migrate {
		return a.migrateState(from, stdout, stderr)
	}
	if !a.checkPlace {
		return ExitOK
	}
	at, err := placeOf(from)
	if err != nil {
		// The next step tells it, or it does not need the state.
		return ExitOK
	}
	key, err := keyFile()
	if err != nil {
		return failure(stderr, err)
	}
	if a.reconfigure {
		former, err := state.Reconfigure(at.home, key, at.bucket, at.inClear)
		if err != nil {
			return failure(stderr, err)
		}
		if former == "" {
			return ExitOK
		}
		return printTo(stderr, paint(stderr, yellow, "Warning:")+" the state that is "+former+" stays there, and nothing uses it any more: what it manages is no longer known.\n")
	}
	var misplaced *state.MisplacedError
	if _, err := at.open(key); errors.As(err, &misplaced) {
		return failure(stderr, err)
	}
	return ExitOK
}

// installPlan installs the providers of a saved plan, or of those of the units of a stack.
func (a *installation) installPlan(from source, path string, stdout, stderr io.Writer) int {
	if a.upgrade {
		return usageError(stderr, "a saved plan has its own versions: init takes no -upgrade with it")
	}
	if a.migrate || a.reconfigure {
		return usageError(stderr, "a saved plan has its own place for the state: init takes neither -migrate-state nor -reconfigure with it")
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
	say := func(text string) { progress(stdout, text+"\n") }
	installed, onMachine := 0, false
	err = registry.Update(ctx, dir, func(locked *registry.Locked) (err error) {
		former := locked.String()
		defer func() {
			if err == nil && a.keepsLocks && saved == nil && locked.String() != former {
				err = errors.New("the versions or their hashes would change in " + registry.LockFile + ", and -lockfile=readonly refuses it: run tofa init without it, and commit the file")
			}
		}()
		remote := module.NewInstaller(ctx, locked.Modules, say)
		remote.Upgrade, remote.Unsigned = a.upgrade, repositories(a.unsigned)
		from := config.Modules(remote)
		if a.keepsModules {
			from = module.NewInstalled(dir)
		}
		required, diags := read(from)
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
		if !a.keepsModules {
			locked.Modules = remote.Locks()
		}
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
