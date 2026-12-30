// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"
)

// command is a command of tofa, or one of its subcommands. What it tells about
// itself gives its help and its manual page.
type command struct {
	// name has the one of its parent: "plan", or "state list".
	name string
	// main tells that it is one of the steps of the usual work.
	main bool
	// arguments are those of the command line, after the options unless they start
	// with something else.
	arguments string
	summary   string
	// description is made of paragraphs. The details are only in the manual page.
	description, details []string
	options              []option
	// idle are the options of tofu that change nothing here, and refused those that are an
	// error. Their texts tell why.
	idle, refused []option
	examples      []example
	// related are the names of the commands that the manual page also refers to.
	related []string
	// lines tells that the command can write what it tells as lines of JSON.
	lines bool
	// documents tells that -json writes one document, which -json-into writes in a file.
	documents   bool
	subcommands []*command
	// run is nil for a command that only has subcommands. Its exit code is then alone, as
	// with tofu, whose groups do not all have the same.
	run   action
	alone int
}

// action does a command, given what follows its name, and returns the exit code,
// or one of the codes below.
type action func(args []string, stdin io.Reader, stdout, stderr io.Writer) int

// What the caller of an action still has to write.
const (
	// helpAsked asks for the help of the command.
	helpAsked = -1 - iota
	// misused asks for its usage, after the error.
	misused
	// changesFound asks for ExitChanges.
	changesFound
	// incomplete is an error that comes from the machines that cannot be reached: what
	// does not depend on them was done.
	incomplete
	// nothingAsked is a command line without any command.
	nothingAsked
)

// option is an option of a command. Its value is empty when it takes none.
type option struct{ name, value, text string }

// example is a command line and what it does.
type example struct{ line, text string }

// withoutInput is the action of a command that never reads its standard input.
func withoutInput(do func(args []string, stdout, stderr io.Writer) int) action {
	return func(args []string, _ io.Reader, stdout, stderr io.Writer) int { return do(args, stdout, stderr) }
}

// branches returns the commands of a list, with their subcommands, for the library. The one
// that the command line names is given to a function, with what follows its name.
func branches(list []*command, found func(one *command, args []string)) []*cli.Command {
	var commands []*cli.Command
	for _, one := range list {
		commands = append(commands, bare(&cli.Command{
			Name: one.word(), Commands: branches(one.subcommands, found), SkipFlagParsing: true,
			Action: func(_ context.Context, parsed *cli.Command) error {
				found(one, argumentsOf(parsed))
				return nil
			},
		}))
	}
	return commands
}

// commandNamed returns the command of a list, or of their subcommands, that has a name.
func commandNamed(list []*command, name string) *command {
	for _, one := range list {
		if one.name == name {
			return one
		}
		if found := commandNamed(one.subcommands, name); found != nil {
			return found
		}
	}
	return nil
}

// word returns the last word of the name of a command.
func (c *command) word() string { return c.name[strings.LastIndex(c.name, " ")+1:] }

// do runs a command and completes what it writes.
func (c *command) do(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	run := c.run
	if run == nil {
		run = c.needSubcommand
	}
	switch code := run(args, stdin, stdout, stderr); code {
	case helpAsked:
		for _, one := range c.subcommands {
			if slices.Contains(args, one.word()) {
				return printTo(stdout, one.help())
			}
		}
		return printTo(stdout, c.help())
	case misused:
		_ = printTo(quiet(stderr), "\nUsage: "+c.synopsis()+"\nFor more help: tofa "+c.name+" -help\n")
		return ExitError
	default:
		return code
	}
}

func (c *command) needSubcommand(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags(c.name)
	if code, ok := parse(flags, args, stderr); !ok {
		return code
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "%s %s has no subcommand named %q.%s\nFor all of them: tofa %s -help\n", paint(stderr, red, "tofa:"), c.name, harmless(flags.Arg(0)), didYouMean(flags.Arg(0), c.subcommands), c.name)
	} else {
		_ = printTo(stdout, c.help())
	}
	return c.alone
}

// globalName is the name of what comes before a command.
const globalName = "tofa"

// whenParsed is called with the options of each command that is run, nil for
// nothing. The tests compare them with what the help tells.
var whenParsed func(*flagSet)

// parse parses the options of a command. The command ends with the code when ok is
// false.
func parse(flags *flagSet, args []string, stderr io.Writer, subcommands ...*cli.Command) (code int, ok bool) {
	if flags.name == globalName {
		addNoColor(flags)
	} else {
		addCommon(flags, viewOf(stderr))
		if one := commandNamed(commands(), flags.name); one != nil {
			one.addOptions(flags, viewOf(stderr))
		}
	}
	if whenParsed != nil {
		whenParsed(flags)
	}
	switch err := flags.parse(args, subcommands...); {
	case errors.Is(err, errHelp):
		return helpAsked, false
	case err != nil:
		return usageError(stderr, err.Error()), false
	}
	if err := viewOf(stderr).openEvents(); err != nil {
		return failure(stderr, err), false
	}
	return ExitOK, true
}
