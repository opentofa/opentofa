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
	"github.com/opentofa/opentofa/internal/state"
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
	sshConfig, parallelism := addSSHConfig(flags), addParallelism(flags)
	wave := flags.Int("wave", 0)
	count, missing := 0, ""
	if command == "run" {
		count, missing = 1, "run needs an action, such as action.command.backup"
	}
	most := count
	if command == "apply" {
		most = 1
	}
	var from source
	addSource(flags, &from)
	if code, ok := parseArguments(flags, args, count, most, missing, stderr); !ok {
		return code
	}
	if command == "run" {
		planned = plan.RunAction(flags.Arg(0))
	}
	if *wave < 0 {
		return usageError(stderr, "a wave has at least one machine")
	}
	from.sshConfig, from.parallelism = *sshConfig, *parallelism
	if command == "apply" && flags.NArg() == 1 {
		if isDirectory(flags.Arg(0)) {
			return usageError(stderr, givenDirectory(flags, flags.Arg(0)))
		}
		if len(from.inputs) > 0 {
			return usageError(stderr, "a saved plan already has its variables: apply takes no -var with it")
		}
		return applySaved(from, flags.Arg(0), *wave, stdout, stderr)
	}

	if command == "run" {
		if from, err := one(from); err != nil {
			return failure(stderr, err)
		} else if from.unit != nil {
			return changeOne(command, planned, from, *wave, *confirmed, stdin, stdout, stderr)
		}
	}
	// The answers for the next units stay in the same buffer.
	answers := bufio.NewReader(stdin)
	return eachUnit(from, command == "destroy", stdout, stderr, func(from source) int {
		if command == "destroy" && from.unit != nil {
			if recorded, err := readState(from); err != nil {
				return failure(stderr, err)
			} else if !applied(recorded) {
				return printTo(stdout, "Nothing to remove.\n")
			}
		}
		return changeOne(command, planned, from, *wave, *confirmed, answers, stdout, stderr)
	})
}

// changeOne makes the changes of a configuration, or of a unit.
func changeOne(command string, planned planner, from source, wave int, confirmed bool, stdin io.Reader, stdout, stderr io.Writer) int {
	if err := from.fill(); err != nil {
		return failure(stderr, err)
	}
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	ask := func() bool { return confirmed || confirm(stdin, stdout, "Type yes to apply these changes:") }
	return changeIn(saved, command, planned, from, wave, ask, stdout, stderr)
}

// changeIn makes the changes of a configuration whose state is in a store, once
// they are confirmed.
func changeIn(saved *state.Store, command string, planned planner, from source, wave int, confirmed func() bool, stdout, stderr io.Writer) int {
	// Nobody else changes the state between the plan and its end.
	unlock, err := lock(saved, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer unlock()

	changes, code := makePlan(planned, command != "apply", from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	defer func() { _ = changes.Close() }()
	changes.WaveSize = wave
	if wave > 0 && !changes.Empty() {
		var names []string
		for _, hosts := range changes.Waves(wave) {
			names = append(names, strings.Join(hosts, ", "))
		}
		if code := printTo(stdout, "Waves: "+strings.Join(names, " | ")+".\n"); code != ExitOK {
			return code
		}
	}
	// Nothing takes back what was once in clear.
	exposes := saved.Converts() && saved.IsInClear()
	if (!changes.Empty() || exposes) && !confirmed() {
		_ = printTo(stdout, "Nothing was changed.\n")
		return ExitError
	}
	count := 0
	err = changes.Apply(func(change *plan.Change) {
		count++
		_ = printTo(stdout, fmt.Sprintf("%s: %s\n", change.Address, paint(stdout, actionStyle(change.Action), string(change.Action)+" done")))
	})
	if err != nil {
		return failure(stderr, err)
	}
	if count > 0 {
		if code := printTo(stdout, paint(stdout, green, fmt.Sprintf("Changes applied: %d.\n", count))); code != ExitOK {
			return code
		}
	}
	if command != "apply" || len(changes.Outputs()) == 0 {
		return ExitOK
	}
	if code := printTo(stdout, paint(stdout, bold, "\nOutputs:\n")); code != ExitOK {
		return code
	}
	if err := plan.ShowOutputs(stdout, changes.Outputs()); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}

// confirm asks whether to go on; only yes is a yes.
func confirm(stdin io.Reader, stdout io.Writer, question string) bool {
	if printTo(stdout, paint(stdout, bold, question)+" ") != ExitOK {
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
	_, _ = fmt.Fprintf(stderr, "%s %s\n", paint(stderr, red, "tofa:"), harmless(err.Error()))
	return ExitError
}
