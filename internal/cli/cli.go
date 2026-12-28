// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package cli implements the tofa command line.
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/version"
)

// Exit codes of the command.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

const usage = `Usage: tofa [options]
       tofa validate [PATH]

Commands:
  validate   check the configuration of PATH, the working directory by default

Options:
  -help     show this help
  -version  show the version
`

// Run executes the command line with the arguments that follow the name of
// the program and returns its exit code.
func Run(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("tofa")
	showVersion := flags.Bool("version", false)

	err := flags.parseGlobal(args)
	switch {
	case errors.Is(err, errHelp):
		return printTo(stdout, usage)
	case err != nil:
		return usageError(stderr, err.Error())
	case !*showVersion && flags.Arg(0) == "validate":
		return validate(flags.Args()[1:], stdout, stderr)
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
	_, _ = fmt.Fprintf(stderr, "tofa: %s\n\n%s", message, usage)
	return ExitUsage
}
