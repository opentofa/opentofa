// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/opentofa/opentofa/internal/config"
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

// runAction does one action.
func runAction(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return change("run", nil, args, stdin, stdout, stderr)
}

// change shows the changes to make, asks for a confirmation and makes them.
func change(command string, planned planner, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags(command)
	confirmed := flags.Bool("auto-approve", false)
	sshConfig := addSSHConfig(flags)
	wave := flags.Int("wave", 0)
	needed, missing := 0, ""
	if command == "run" {
		needed, missing = 1, "run needs an action, such as action.command.backup"
	}
	var from source
	addSource(flags, &from)
	if code, ok := parseArguments(flags, args, needed, needed, missing, stdout, stderr); !ok {
		return code
	}
	if command == "run" {
		planned = plan.RunAction(flags.Arg(0))
	}
	if *wave < 0 {
		return usageError(stderr, "a wave has at least one machine")
	}
	from.sshConfig = *sshConfig

	// Nobody else changes the state between the plan and its end.
	saved, key, err := store(from.dir)
	if err != nil {
		return failure(stderr, err)
	}
	unlock, err := lock(saved, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	defer unlock()

	changes, code := makePlan(planned, command != "apply", from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	defer func() { _ = changes.Close() }()
	changes.WaveSize = *wave
	if *wave > 0 && !changes.Empty() {
		var names []string
		for _, hosts := range changes.Waves(*wave) {
			names = append(names, strings.Join(hosts, ", "))
		}
		if code := printTo(stdout, "Waves: "+strings.Join(names, " | ")+".\n"); code != ExitOK {
			return code
		}
	}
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
	if count > 0 {
		if code := printTo(stdout, fmt.Sprintf("Changes applied: %d.\n", count)); code != ExitOK {
			return code
		}
	}
	if command != "apply" || len(changes.Outputs()) == 0 {
		return ExitOK
	}
	if code := printTo(stdout, "\nOutputs:\n"); code != ExitOK {
		return code
	}
	if err := plan.ShowOutputs(stdout, changes.Outputs()); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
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
	var mistake *configurationError
	if errors.As(err, &mistake) {
		return report(stderr, &config.Config{Files: mistake.files}, mistake.Diagnostics)
	}
	_, _ = fmt.Fprintf(stderr, "tofa: %s\n", err)
	return ExitError
}
