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
	return change("apply", nil, args, stdin, stdout, stderr)
}

// destroy removes all that is managed.
func destroy(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return change("destroy", plan.Destroy, args, stdin, stdout, stderr)
}

// runAction does one action.
func runAction(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return change("run", nil, args, stdin, stdout, stderr)
}

// refresh records in the state what is there.
func refresh(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("refresh")
	sshConfig, parallelism := addSSHConfig(flags), addParallelism(flags)
	options := plan.Options{RefreshOnly: true}
	addChoice(flags, &options.Choice)
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	from.sshConfig, from.parallelism, from.options = *sshConfig, *parallelism, options
	from.tolerant = true
	return together(from, false, false, stdout, stderr, func(from source, stdout, stderr io.Writer) int {
		return changeOne("refresh", from.options.Plan, from, true, nil, stdout, stderr)
	})
}

// change shows the changes to make, asks for a confirmation and makes them. Without a
// planner, the options tell which plan is made.
func change(command string, planned planner, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags(command)
	confirmed := addApprove(flags)
	sshConfig, parallelism := addSSHConfig(flags), addParallelism(flags)
	options := &plan.Options{}
	switch command {
	case "apply":
		options = addOptions(flags)
		addReplace(flags, options)
		addTarget(flags, &options.Choice)
		flags.BoolVar(&options.Destroy, "destroy")
		addWaves(flags, options)
	case "destroy":
		addChoice(flags, &options.Choice)
		addTarget(flags, &options.Choice)
		addWaves(flags, options)
	default:
		flags.IntVar(&options.Wave, "wave")
	}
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
	if problem := checkWaves(flags, *options); problem != "" {
		return usageError(stderr, problem)
	}
	if options.Destroy && options.RefreshOnly {
		return usageError(stderr, "apply takes either -destroy or -refresh-only")
	}
	if problem := checkReplace(*options); problem != "" {
		return usageError(stderr, problem)
	}
	from.sshConfig, from.parallelism, from.options = *sshConfig, *parallelism, *options
	from.asks, from.tolerant = !*confirmed, command != "run"
	if planned == nil {
		planned = from.options.Plan
	}
	if command == "apply" && flags.NArg() == 1 {
		if isDirectory(flags.Arg(0)) {
			return usageError(stderr, givenDirectory(flags, flags.Arg(0)))
		}
		if len(from.inputs) > 0 {
			return usageError(stderr, "a saved plan already has its variables: apply takes no -var with it")
		}
		if from.options.RefreshOnly {
			return usageError(stderr, "a saved plan already tells what is done: apply takes no -refresh-only with it")
		}
		if from.options.Destroy {
			return usageError(stderr, "a saved plan already tells what is done: apply takes no -destroy with it")
		}
		if len(from.options.Replace) > 0 {
			return usageError(stderr, "a saved plan already tells what it replaces: apply takes no -replace with it")
		}
		if len(from.targets()) > 0 {
			return usageError(stderr, "a saved plan already tells what it is about: apply takes no -target with it")
		}
		if from.options.Choice != nil {
			return usageError(stderr, "a saved plan already has its hosts: apply takes no -host nor -label with it")
		}
		from.tolerant = false
		return applySaved(from, flags.Arg(0), stdout, stderr)
	}

	if from.options.Destroy {
		// From here on, it is the command destroy.
		command, planned, from.options.Destroy = "destroy", plan.Destroy, false
	}
	if command == "run" {
		if from, err := one(from); err != nil {
			return failure(stderr, err)
		} else if from.unit != nil {
			return changeOne(command, planned, from, *confirmed, stdin, stdout, stderr)
		}
	}
	// The answers for the next units stay in the same buffer.
	answers := bufio.NewReader(stdin)
	return together(from, command == "destroy", false, stdout, stderr, func(from source, stdout, stderr io.Writer) int {
		if command == "destroy" {
			if nothing, err := nothingToRemove(from); err != nil {
				return failure(stderr, err)
			} else if nothing {
				return printTo(stdout, "Nothing to remove.\n")
			}
		}
		return changeOne(command, planned, from, *confirmed, answers, stdout, stderr)
	})
}

// nothingToRemove tells whether a unit has nothing left: those that it depends on may
// have nothing to give it any more.
func nothingToRemove(from source) (bool, error) {
	if from.unit == nil {
		return false, nil
	}
	recorded, err := readState(from)
	return err == nil && !applied(recorded), err
}

// changeOne makes the changes of a configuration, or of a unit.
func changeOne(command string, planned planner, from source, confirmed bool, stdin io.Reader, stdout, stderr io.Writer) int {
	if from.aside != "" {
		return from.leave(stdout)
	}
	var missing *errNotApplied
	if err := from.fill(); errors.As(err, &missing) && from.unchosen {
		return from.leaveUnchosen(stdout)
	} else if err != nil {
		return failure(stderr, err)
	}
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	question := func() bool { return confirm(stdin, stdout, "Type yes to apply these changes:") }
	ask := func() bool {
		return confirmed || from.ask != nil && from.ask(question) || from.ask == nil && question()
	}
	return changeIn(saved, command, planned, from, ask, stdout, stderr)
}

// changeIn makes the changes of a configuration whose state is in a store, once
// they are confirmed.
func changeIn(saved *state.Store, command string, planned planner, from source, confirmed func() bool, stdout, stderr io.Writer) int {
	entry, err := from.entry(command)
	if err != nil {
		return failure(stderr, err)
	}
	// Nobody else changes the state between the plan and its end.
	unlock, err := lock(saved, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer unlock()

	changes, code := makePlan(planned, command != "apply" || from.options.Recalls(), from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	defer func() { _ = changes.Close() }()
	// Nothing takes back what was once in clear.
	exposes := saved.Converts() && saved.IsInClear()
	if (!changes.Empty() || exposes) && !confirmed() {
		_ = printTo(stdout, "Nothing was changed.\n")
		return ExitError
	}
	if from.options.RefreshOnly && !changes.Empty() {
		former, err := saved.Read()
		if err != nil {
			return failure(stderr, err)
		}
		backup, err := backUp(saved, former)
		if err != nil {
			return failure(stderr, err)
		}
		defer func() { _ = printTo(stderr, backup) }()
	}
	entry.Changes = changes.Entries(false)
	saved.Describe(entry)
	if len(entry.Changes) > 0 {
		if err := saved.Begin(); err != nil {
			return failure(stderr, err)
		}
	}
	count := 0
	err = changes.Apply(func(change *plan.Change) {
		count++
		saved.Tell(change.Entry())
		_ = printTo(stdout, fmt.Sprintf("%s: %s\n", change.Address, paint(stdout, actionStyle(change.Action), string(change.Action)+" done")))
	})
	err = errors.Join(err, saved.End(resultOf(err), changes.Entries(true)))
	if from.halted != nil && errors.Is(err, plan.ErrWaveFailed) {
		from.halted.Store(true)
	}
	if err != nil {
		return failure(stderr, err)
	}
	if count > 0 {
		if code := printTo(stdout, paint(stdout, green, fmt.Sprintf("Changes applied: %d.\n", count))); code != ExitOK {
			return code
		}
		if code := printTo(stdout, changes.Rest()); code != ExitOK {
			return code
		}
	}
	if command != "apply" || len(changes.Outputs()) == 0 {
		return from.complete(changes, stderr)
	}
	if code := printTo(stdout, paint(stdout, bold, "\nOutputs:\n")); code != ExitOK {
		return code
	}
	if err := plan.ShowOutputs(stdout, changes.Outputs()); err != nil {
		return failure(stderr, err)
	}
	return from.complete(changes, stderr)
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
