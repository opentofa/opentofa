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
	name, from, code, ok := parseNamed(newFlags("state rm"), args, "state rm needs the address of a resource, such as file.motd, or a host, such as host.web1", stdout, stderr)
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
