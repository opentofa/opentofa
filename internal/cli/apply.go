// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
)

// apply makes the machines match the configuration.
func apply(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return change("apply", plan.New, args, stdin, stdout, stderr)
}

// destroy removes all that is managed.
func destroy(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return change("destroy", plan.Destroy, args, stdin, stdout, stderr)
}

// change shows the changes to make, asks for a confirmation and makes them.
func change(command string, planned planner, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags(command)
	confirmed := flags.Bool("auto-approve", false)
	sshConfig := addSSHConfig(flags)
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	from.sshConfig = *sshConfig

	// Nobody else changes the state between the plan and its end.
	saved, key, err := store(from.dir)
	if err != nil {
		return failure(stderr, err)
	}
	unlock, err := saved.Lock()
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	defer func() { _ = unlock() }()

	changes, code := makePlan(planned, from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	defer func() { _ = changes.Close() }()
	if !changes.Empty() && !*confirmed && !confirm(stdin, stdout) {
		_ = printTo(stdout, "Nothing was changed.\n")
		return ExitError
	}
	count := 0
	err = changes.Apply(func(change *plan.Change) {
		count++
		_ = printTo(stdout, fmt.Sprintf("%s: %s done\n", change.Address, change.Action))
	})
	if err != nil {
		return failure(stderr, err)
	}
	if count == 0 {
		return ExitOK
	}
	return printTo(stdout, fmt.Sprintf("Changes applied: %d.\n", count))
}

// confirm asks whether to go on; only yes is a yes.
func confirm(stdin io.Reader, stdout io.Writer) bool {
	if printTo(stdout, "Type yes to apply these changes: ") != ExitOK {
		return false
	}
	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	return strings.TrimSpace(answer) == "yes"
}

func failure(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "tofa: %s\n", err)
	return ExitError
}
