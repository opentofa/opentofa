// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package cli implements the tofa command line.
package cli

import (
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

// global is what comes before the name of the command, then the command.
type global struct {
	directory string
	version   bool
	// command is nil when nothing names one. The arguments follow its name.
	command   *command
	arguments []string
	// code ends the command, unless ok is true.
	code int
	ok   bool
}

// parseGlobal parses a command line up to the name of its command.
func parseGlobal(args []string, stderr io.Writer) *global {
	g := &global{}
	flags := newFlags("tofa")
	flags.BoolVar(&g.version, "version")
	flags.StringVar(&g.directory, "chdir")
	g.code, g.ok = parse(flags, args, stderr, branches(commands(), func(one *command, args []string) { g.command, g.arguments = one, args })...)
	switch {
	case !g.ok:
	case g.version && g.command != nil:
		g.code, g.ok = usageError(stderr, fmt.Sprintf("unexpected argument %q", g.command.word())), false
	case flags.NArg() > 0:
		g.code, g.ok = usageError(stderr, fmt.Sprintf("unexpected argument %q", flags.Arg(0))), false
	case g.command == nil && !g.version:
		g.code, g.ok = usageError(stderr, "a command or an option is required"), false
	}
	return g
}

// execute does what a command line asks and returns the exit code.
func (g *global) execute(stdin io.Reader, stdout, stderr io.Writer) int {
	switch {
	case g.code == helpAsked:
		return printTo(stdout, overview())
	case !g.ok:
		_ = printTo(stderr, "\n"+overview())
		return ExitUsage
	case g.version:
		return printTo(stdout, "tofa "+version.Version+"\n")
	}
	startedIn = g.directory
	if g.directory != "" {
		if err := os.Chdir(g.directory); err != nil {
			return failure(stderr, err)
		}
	}
	return g.command.do(g.arguments, stdin, stdout, stderr)
}

// printTo writes text and reports a failed write, such as a full disk, in the
// exit code.
func printTo(w io.Writer, text string) int {
	if _, err := io.WriteString(w, text); err != nil {
		return ExitError
	}
	return ExitOK
}

// usageError reports a mistake in the command line. The caller of the command adds how
// to use it.
func usageError(stderr io.Writer, message string) int {
	_, _ = fmt.Fprintf(stderr, "%s %s\n", paint(stderr, red, "tofa:"), message)
	return misused
}
