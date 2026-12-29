// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/opentofa/opentofa/internal/state"
)

// changeState does what the subcommands of state do.
func changeState(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "rm" {
		return removeState(args[1:], stdout, stderr)
	}
	if code, ok := parse(newFlags("state"), args, stdout, stderr); !ok {
		return code
	}
	return usageError(stderr, "state needs its subcommand: rm")
}

// removeState removes resources from the state without reaching any machine.
func removeState(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state rm")
	if code, ok := parseArguments(flags, args, 1, 1, "state rm needs the address of a resource, such as file.motd, or a host, such as host.web1", stdout, stderr); !ok {
		return code
	}
	saved, _, err := store(".")
	if err != nil {
		return failure(stderr, err)
	}
	forgotten, err := forgetIn(saved, flags.Arg(0))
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
func forgetIn(store *state.Store, name string) (forgotten []string, err error) {
	unlock, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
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
	if err := store.Write(recorded); err != nil {
		return nil, err
	}
	return forgotten, store.Prune(recorded)
}
