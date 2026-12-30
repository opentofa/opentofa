// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/state"
)

// forceUnlock removes the lock of a command that no longer runs, once it is confirmed.
func forceUnlock(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("force-unlock")
	force := flags.Bool("force", false)
	name, from, code, ok := parseNamed(flags, args, "force-unlock needs the ID of the lock, which the command that finds it shows", stderr)
	if !ok {
		return code
	}
	if !*force && !confirm(stdin, stdout, "Another command may be changing the state. Type yes to remove its lock:") {
		_ = printTo(stdout, "The state is still locked.\n")
		return ExitError
	}
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	if err := saved.Unlock(name); err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, "The state is unlocked.\n")
}

// push sends the state that a former command could not send to its bucket.
func push(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("push"), args, stderr)
	if !ok {
		return code
	}
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	if err := saved.Push(); err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, "The state is sent.\n")
}

// migrateState moves the state of a configuration, or of a unit, from where the last command
// had it to where the configuration keeps it. It is no mistake if it is already there.
func (a *installation) migrateState(from source, stdout, stderr io.Writer) int {
	key, err := keyFile()
	if err != nil {
		return failure(stderr, err)
	}
	at, err := placeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	entry, err := from.entry("init -migrate-state")
	if err != nil {
		return failure(stderr, err)
	}
	yes := a.agreed
	agreed := func(former string) bool {
		yes = yes || confirm(a.answers, stdout, "The state is "+former+". Type yes to move it to where the configuration keeps it:")
		return yes
	}
	var saved *state.Store
	var former string
	err = whileLocked(stderr, func() (err error) {
		saved, former, err = state.Move(at.home, key, at.bucket, at.inClear, entry, agreed)
		return err
	})
	var there *state.AlreadyError
	if errors.As(err, &there) {
		return printTo(stdout, "The state is where the configuration keeps it: it is not moved.\n")
	}
	if err != nil {
		return failure(stderr, err)
	}
	warnNewKey(stderr, saved, key)
	how := ""
	if at.inClear {
		how = ", in clear: whoever can read it reads its secrets"
	}
	return printTo(stdout, fmt.Sprintf("The state was %s. It is now where the configuration keeps it%s.\n", former, how))
}
