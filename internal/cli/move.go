// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/state"
)

// push sends the state that a former command could not send to its bucket.
func push(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("push"), args, stdout, stderr)
	if !ok {
		return code
	}
	saved, _, err := store(from.dir)
	if err != nil {
		return failure(stderr, err)
	}
	if err := saved.Push(); err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, "The state is sent.\n")
}

// migrateState moves the state of a configuration from where the last command
// had it to where the configuration keeps it. It is no mistake if it is already there.
func migrateState(from source, stdout, stderr io.Writer) int {
	key, err := keyFile()
	if err != nil {
		return failure(stderr, err)
	}
	bucket, err := place(from.dir)
	if err != nil {
		return failure(stderr, err)
	}
	saved, former, err := state.Move(from.dir, key, bucket)
	var there *state.AlreadyError
	if errors.As(err, &there) {
		return printTo(stdout, "The state is where the configuration keeps it: it is not moved.\n")
	}
	if err != nil {
		return failure(stderr, err)
	}
	warnNewKey(stderr, saved, key)
	return printTo(stdout, fmt.Sprintf("The state was %s. It is now where the configuration keeps it.\n", former))
}

// forceUnlock removes the lock of a command that no longer runs.
func forceUnlock(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("force-unlock")
	code, ok := parseArguments(flags, args, 1, 1, "force-unlock needs the ID of the lock, which the command that finds it shows", stdout, stderr)
	if !ok {
		return code
	}
	saved, _, err := store(".")
	if err != nil {
		return failure(stderr, err)
	}
	if err := saved.Unlock(flags.Arg(0)); err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, "The state is unlocked.\n")
}
