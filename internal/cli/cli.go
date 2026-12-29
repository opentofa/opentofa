// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package cli implements the tofa command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/opentofa/opentofa/internal/version"
)

// Exit codes of the command.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

const usage = `Usage: tofa [options]
       tofa [options] COMMAND [command options] [arguments]

Commands, on the configuration of the working directory, or on the units of its
stack:
  init       install the published providers and the remote modules of the
             configuration
  validate   check the configuration, or the one of the PATH that is given
  test       run the tests of the configuration, without any machine
  docs       show the documentation of a module, in Markdown
  graph      show what waits for what, in the DOT language of Graphviz
  fmt        write the configuration files in the canonical format, and list
             those that change; given files or directories, those ones, and given
             -, from the standard input to the standard output
  plan       show the changes to make, without making them
  show       show the saved PLAN that is given or, with -json, the state
  apply      show the changes, ask for a confirmation and make them; given a
             saved PLAN, make its changes without asking
  destroy    remove all that is managed, once confirmed
  run        given an ACTION, do it once confirmed
  output     show the outputs of the last apply or, given a NAME, the value of
             one
  state rm   given the ADDRESS of a resource or of a host, stop managing it
             without reaching the machine
  import     given the ADDRESS of a declared resource and the ID of an object
             that exists, start managing it, unchanged
  discover   given a HOST, write what declares the packages of -package as they
             are on it, without changing anything
  push       send to its bucket the state that a former command could not send
  force-unlock
             given the ID of a lock, remove the one of a command that no longer
             runs

Command options:
  -var NAME=VALUE   give a value to a variable; can be repeated
  -unit=NAME        of the units of a stack, work on this one only
  -ssh-config=FILE  for ssh, the configuration file to use
  -auto-approve     with apply and destroy, make the changes without asking
  -out=FILE         with plan, save it, encrypted, to apply it later; with
                    discover, the new directory of a module to write
  -parallelism=N    with plan, apply, destroy and run, do at most N operations
                    at the same time
  -wave=N           change N machines, then the next ones if all went well
  -type=TYPE        with graph, draw this operation: plan, or plan-destroy for
                    the order in which destroy removes what is managed
  -raw              with output, write the value of NAME without quotes nor a
                    line end
  -json             with output, as JSON, with the sensitive values; with show
                    and plan, as JSON, without them; with docs, what the files
                    declare, as JSON; with validate, the errors, as JSON
  -write            with docs, put it in README.md, between its two markers
  -package=NAME     with discover, look for what this package has; can be
                    repeated
  -privileged       with discover, read as root
  -upgrade          with init, choose the newest versions that fit
  -migrate-state    with init, move the state first to where the configuration
                    keeps it
  -plan=FILE        with init, install the providers of this saved plan instead
  -allow-unsigned=NAME
                    with init, accept this provider, or the modules of this
                    repository, without a signature; can be repeated
  -platform=OS_ARCH
                    with init, install the providers that run on a machine for
                    its platform too, such as linux_arm64; can be repeated
  -check            with docs, fail when README.md is missing or out of date;
                    with fmt, change nothing, list the files that are not in
                    the canonical format, and fail when there is one
  -diff             with fmt, change nothing and show what would change
  -recursive        with fmt, go through the subdirectories too
  -no-color         show no color, even on a terminal

Options:
  -chdir=DIR  go to this directory before anything else
  -help       show this help
  -version    show the version
  -no-color   as with a command
`

// execute runs the command line and returns its exit code.
func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("tofa")
	showVersion := flags.Bool("version", false)
	directory := flags.String("chdir")
	addNoColor(flags)
	if !disablesColor(args) {
		stdout, stderr = screenOf(stdout), screenOf(stderr)
	}
	err := flags.parseGlobal(args)
	startedIn = *directory
	if err == nil && *directory != "" {
		if err := os.Chdir(*directory); err != nil {
			return failure(stderr, err)
		}
	}
	switch {
	case errors.Is(err, errHelp):
		return printTo(stdout, usage)
	case err != nil:
		return usageError(stderr, err.Error())
	case !*showVersion && flags.Arg(0) == "init":
		return initialize(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "validate":
		return validate(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "test":
		return test(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "docs":
		return showDocs(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "graph":
		return showGraph(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "fmt":
		return format(flags.Args()[1:], stdin, stdout, stderr)
	case !*showVersion && flags.Arg(0) == "plan":
		return showPlan(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "show":
		return show(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "apply":
		return apply(flags.Args()[1:], stdin, stdout, stderr)
	case !*showVersion && flags.Arg(0) == "destroy":
		return destroy(flags.Args()[1:], stdin, stdout, stderr)
	case !*showVersion && flags.Arg(0) == "run":
		return runAction(flags.Args()[1:], stdin, stdout, stderr)
	case !*showVersion && flags.Arg(0) == "output":
		return showOutput(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "state":
		return changeState(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "import":
		return importObject(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "discover":
		return discover(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "push":
		return push(flags.Args()[1:], stdout, stderr)
	case !*showVersion && flags.Arg(0) == "force-unlock":
		return forceUnlock(flags.Args()[1:], stdout, stderr)
	case flags.NArg() > 0:
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", flags.Arg(0)))
	case *showVersion:
		return printTo(stdout, "tofa "+version.Version+"\n")
	default:
		return usageError(stderr, "a command or an option is required")
	}
}

// printTo writes text and reports a failed write, such as a full disk, in the
// exit code.
func printTo(w io.Writer, text string) int {
	if _, err := io.WriteString(w, text); err != nil {
		return ExitError
	}
	return ExitOK
}

func usageError(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintf(stderr, "%s %s\n\n%s", paint(stderr, red, "tofa:"), message, usage)
	return ExitUsage
}
