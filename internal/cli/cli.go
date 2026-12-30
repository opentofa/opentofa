// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package cli implements the tofa command line.
package cli

import (
	"github.com/hashicorp/hcl/v2"

	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Exit codes of the command.
const (
	ExitOK    = 0
	ExitError = 1
	// ExitChanges is only the one of plan -detailed-exitcode.
	ExitChanges = 2
)

// global is what comes before the name of the command, then the command.
type global struct {
	directory string
	// command is nil when nothing names one. The arguments follow its name.
	command   *command
	arguments []string
	// installs and uninstalls are the options of the completion.
	installs, uninstalls bool
	// unknown is what follows the option of the help without being a command.
	unknown string
	// code ends the command, unless ok is true.
	code int
	ok   bool
}

// parseGlobal parses a command line up to the name of its command.
func parseGlobal(args []string, stderr io.Writer) *global {
	g := &global{}
	flags := newFlags(globalName)
	// It is the command of this name, as with tofu: versionFirst has replaced it.
	flags.Bool("version", false)
	flags.StringVar(&g.directory, "chdir")
	flags.BoolVar(&g.installs, installOption.name)
	flags.BoolVar(&g.uninstalls, uninstallOption.name)
	g.code, g.ok = parse(flags, versionFirst(args), stderr, branches(commands(), func(one *command, args []string) { g.command, g.arguments = one, args })...)
	g.unknown = flags.Arg(0)
	switch {
	case !g.ok:
	case g.installs && g.uninstalls:
		g.code, g.ok = usageError(stderr, "-install-autocomplete and -uninstall-autocomplete undo each other: give one of them"), false
	case g.installs || g.uninstalls:
		// What follows is not looked at, as with tofu.
	case flags.NArg() > 0:
		g.ok = false
		_, _ = fmt.Fprintf(stderr, "%s there is no command named %q.%s\nFor all the commands: tofa -help\n", paint(stderr, red, "tofa:"), harmless(flags.Arg(0)), didYouMean(flags.Arg(0), commands()))
	case g.command == nil:
		g.code, g.ok = nothingAsked, false
	}
	return g
}

// versionFirst returns the arguments with the name of the command version in place of the
// global option: its own options can follow both.
func versionFirst(args []string) []string {
	for i := 0; i < len(args); i++ {
		switch name := strings.TrimPrefix(strings.TrimPrefix(args[i], "-"), "-"); {
		case !strings.HasPrefix(args[i], "-") || name == "":
			return args
		case name == "version" || name == "v":
			replaced := slices.Clone(args)
			replaced[i] = "version"
			return replaced
		case name == "chdir":
			// Its value is the next one.
			i++
		}
	}
	return args
}

// execute does what a command line asks and returns the exit code.
func (g *global) execute(stdin io.Reader, stdout, stderr io.Writer) int {
	switch {
	case g.code == helpAsked && g.command != nil:
		return printTo(stdout, g.command.help())
	case g.code == helpAsked:
		if g.unknown != "" {
			return failure(stderr, fmt.Errorf("there is no command named %q.%s", harmless(g.unknown), didYouMean(g.unknown, commands())))
		}
		return printTo(stdout, overview())
	case g.code == nothingAsked:
		_ = printTo(stdout, overview())
		return ExitError
	case g.code == misused:
		_ = printTo(stderr, "\nFor all the commands: tofa -help\n")
		return ExitError
	case !g.ok:
		return ExitError
	}
	if g.installs || g.uninstalls {
		return installAutocomplete(g.uninstalls, stdout, stderr)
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
	tellDiagnostics(stderr, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: message}})
	stderr = quiet(stderr)
	_, _ = fmt.Fprintf(stderr, "%s %s\n", paint(stderr, red, "tofa:"), message)
	return misused
}

// didYouMean proposes the command of a list whose name is the closest to a word, and is
// empty when none is.
func didYouMean(word string, list []*command) string {
	closest, distance := "", len(word)/3+2
	for _, one := range list {
		if found := changesBetween(word, one.word()); found < distance {
			closest, distance = one.word(), found
		}
	}
	if closest == "" {
		return ""
	}
	return fmt.Sprintf(" Did you mean %q?", closest)
}

// changesBetween counts the letters to add, remove, replace or swap to go from a word to
// another one.
func changesBetween(a, b string) int {
	var before, last []int
	next := make([]int, len(b)+1)
	for j := range next {
		next[j] = j
	}
	for i := range len(a) {
		before, last, next = last, next, make([]int, len(b)+1)
		next[0] = i + 1
		for j := range len(b) {
			replaced := last[j]
			if a[i] != b[j] {
				replaced++
			}
			next[j+1] = min(replaced, last[j+1]+1, next[j]+1)
			if i > 0 && j > 0 && a[i] == b[j-1] && a[i-1] == b[j] {
				next[j+1] = min(next[j+1], before[j-1]+1)
			}
		}
	}
	return next[len(b)]
}
