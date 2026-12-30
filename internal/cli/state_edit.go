// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/opentofa/opentofa/internal/state"
)

// parseState parses the arguments of a subcommand of state that takes some. The text tells
// what is missing without them.
func parseState(count int, missing string, flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	from = newSource(".")
	flags.StringVar(&from.unitName, "unit")
	code, ok = parseArguments(flags, args, count, count, missing, stderr)
	return from, code, ok
}

// parseAddresses parses the arguments of a command that takes any number of addresses.
func parseAddresses(flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	from = newSource(".")
	flags.StringVar(&from.unitName, "unit")
	if code, ok = parse(flags, args, stderr); !ok {
		return from, code, false
	}
	if dir := directoryAmong(flags); dir != "" {
		return from, usageError(stderr, givenDirectory(flags, dir)), false
	}
	return from, ExitOK, true
}

// readFor reads the state of a subcommand that changes nothing.
func readFor(from source) (*state.State, error) {
	saved, err := storeOf(from)
	if err != nil {
		return nil, err
	}
	return saved.Read()
}

// named returns the addresses of what some names mean in a state, each one once. Each
// name must have a meaning.
func named(recorded *state.State, names []string) ([]string, error) {
	var found []string
	for _, name := range names {
		addresses := recorded.Named(name)
		if len(addresses) == 0 {
			return nil, fmt.Errorf("nothing in the state is %s or is on it", name)
		}
		found = append(found, addresses...)
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// listState lists the addresses of what is managed.
func listState(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state list")
	from, code, ok := parseAddresses(flags, args, stderr)
	if !ok {
		return code
	}
	recorded, err := readFor(from)
	if err != nil {
		return failure(stderr, err)
	}
	addresses := recorded.Addresses()
	if flags.NArg() > 0 {
		if addresses, err = named(recorded, flags.Args()); err != nil {
			return failure(stderr, err)
		}
	}
	for _, address := range addresses {
		if code := printTo(stdout, harmless(address)+"\n"); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// removeState removes resources from the state without reaching any machine.
func removeState(args []string, stdout, stderr io.Writer) int {
	name, from, code, ok := parseNamed(newFlags("state rm"), args, "state rm needs the address of a resource, such as file.motd, or a host, such as host.web1", stderr)
	if !ok {
		return code
	}
	from, err := one(from)
	if err != nil {
		return failure(stderr, err)
	}
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	forgotten, err := forgetIn(saved, name, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	for _, address := range forgotten {
		if code := printTo(stdout, address+": forgotten, nothing else was changed\n"); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// forgetIn forgets a resource, or all those of a host, and returns their
// addresses.
func forgetIn(store *state.Store, name string, stderr io.Writer) (forgotten []string, err error) {
	unlock, err := lock(store, stderr)
	if err != nil {
		return nil, err
	}
	defer unlock()
	recorded, err := store.Read()
	if err != nil {
		return nil, err
	}
	for _, address := range slices.Sorted(maps.Keys(recorded.Resources)) {
		if name == address || name == "host."+recorded.Resources[address].Host {
			forgotten = append(forgotten, address)
			delete(recorded.Resources, address)
		}
	}
	if _, ok := recorded.Objects[name]; ok {
		forgotten = append(forgotten, name)
		delete(recorded.Objects, name)
	}
	if len(forgotten) == 0 {
		return nil, fmt.Errorf("nothing in the state is %s or is on it", name)
	}
	_, _ = io.WriteString(stderr, paint(stderr, yellow, store.Notice()))
	if err := store.Write(recorded); err != nil {
		return nil, err
	}
	return forgotten, store.Prune(recorded)
}
