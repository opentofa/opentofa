// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"
)

// flagSet has the options of a command and, once they are parsed, its arguments. The
// options can be before the arguments, after them or between them, with one dash or two.
type flagSet struct {
	name  string
	flags []cli.Flag
	// given are the names of the options of the command line.
	given     []string
	arguments []string
	// line is the command line, after the name of the command.
	line []string
	help bool
	// refused tells why an option of the command line is refused.
	refused string
}

// newFlags returns the options of a command, which all have the one of the help.
func newFlags(name string) *flagSet {
	f := &flagSet{name: name}
	f.add([]string{"help", "h"}, func(text string) error { return setBool(&f.help, text) }, true)
	return f
}

// setter is an option, as the library sees it.
type setter struct {
	set    func(text string) error
	isBool bool
}

func (s *setter) Set(text string) error { return s.set(text) }
func (s *setter) String() string        { return "" }
func (s *setter) Get() any              { return nil }
func (s *setter) IsBoolFlag() bool      { return s.isBool }

func (f *flagSet) add(names []string, set func(text string) error, isBool bool) {
	f.flags = append(f.flags, &cli.GenericFlag{Name: names[0], Aliases: names[1:], Local: true, Value: &setter{func(text string) error {
		if err := set(taken(text)); err != nil {
			return err
		}
		if !slices.Contains(f.given, names[0]) {
			f.given = append(f.given, names[0])
		}
		return nil
	}, isBool}})
}

// Func adds an option that takes a value, which a function gets each time.
func (f *flagSet) Func(name string, set func(text string) error) {
	f.add([]string{name}, set, false)
}

// Bool adds an option that takes no value, or true or false after an equals sign.
func (f *flagSet) Bool(name string, value bool) *bool {
	set := &value
	f.BoolVar(set, name)
	return set
}

func (f *flagSet) BoolVar(value *bool, name string) {
	f.add([]string{name}, func(text string) error { return setBool(value, text) }, true)
}

func setBool(value *bool, text string) error {
	set, err := strconv.ParseBool(text)
	if err != nil {
		return errors.New("it is true or false")
	}
	*value = set
	return nil
}

func (f *flagSet) String(name string) *string {
	value := new(string)
	f.StringVar(value, name)
	return value
}

func (f *flagSet) StringVar(value *string, name string) {
	f.Func(name, func(text string) error { *value = text; return nil })
}

func (f *flagSet) Int(name string, value int) *int {
	set := &value
	f.IntVar(set, name)
	return set
}

func (f *flagSet) IntVar(value *int, name string) {
	f.Func(name, func(text string) error {
		number, err := strconv.Atoi(text)
		if err != nil {
			return errors.New("it is a whole number")
		}
		*value = number
		return nil
	})
}

// isGiven tells whether the command line has an option.
func (f *flagSet) isGiven(name string) bool { return slices.Contains(f.given, name) }

// names returns the names of the options in order, without the one of the help.
func (f *flagSet) names() []string {
	var names []string
	for _, one := range f.flags[1:] {
		names = append(names, one.Names()[0])
	}
	slices.Sort(names)
	return names
}

// Args returns the arguments that are not options.
func (f *flagSet) Args() []string { return f.arguments }

func (f *flagSet) NArg() int { return len(f.arguments) }

func (f *flagSet) Arg(i int) string {
	if i >= len(f.arguments) {
		return ""
	}
	return f.arguments[i]
}

// without returns the command to type, without one of its arguments. The values of the
// variables may be secrets: they are not shown.
func (f *flagSet) without(argument string) string {
	words, removed := []string{f.name}, false
	for i, one := range f.line {
		name, value, _ := strings.Cut(one, "=")
		switch {
		case !removed && one == argument && (i == 0 || !f.takesValue(f.line[i-1])):
			removed = true
			continue
		case strings.TrimLeft(name, "-") == "var" && strings.HasPrefix(name, "-") && value != "":
			variable, _, _ := strings.Cut(value, "=")
			one = "-var=" + variable + "=..."
		case i > 0 && strings.HasPrefix(f.line[i-1], "-") && strings.TrimLeft(f.line[i-1], "-") == "var":
			variable, _, _ := strings.Cut(one, "=")
			one = variable + "=..."
		}
		words = append(words, shellWord(harmless(one)))
	}
	return strings.Join(words, " ")
}

// takesValue tells whether a word of the command line is an option whose value is the next
// one.
func (f *flagSet) takesValue(word string) bool {
	name := strings.TrimPrefix(strings.TrimPrefix(word, "-"), "-")
	return name != word && slices.ContainsFunc(f.flags, func(one cli.Flag) bool {
		generic, ok := one.(*cli.GenericFlag)
		return ok && slices.Contains(one.Names(), name) && !generic.Value.(*setter).isBool
	})
}

// errHelp tells that the help was asked.
var errHelp = errors.New("help")

func (f *flagSet) parse(args []string, subcommands ...*cli.Command) error {
	f.line = args
	err := bare(&cli.Command{Name: f.name, Flags: f.flags, Commands: subcommands, Action: func(_ context.Context, parsed *cli.Command) error {
		f.arguments = argumentsOf(parsed)
		return nil
	}}).Run(context.Background(), append([]string{f.name}, kept(args)...))
	switch {
	case f.help:
		return errHelp
	case f.refused != "":
		return errors.New(f.refused)
	case err != nil:
		return errors.New(strings.ReplaceAll(err.Error(), quotedGuard, ""))
	}
	return nil
}

func argumentsOf(parsed *cli.Command) []string {
	list := slices.Clone(parsed.Args().Slice())
	for i := range list {
		list[i] = taken(list[i])
	}
	return list
}

// bare removes from a command of the library all that it adds, tells or decides on its own.
func bare(one *cli.Command) *cli.Command {
	one.HideHelp, one.HideHelpCommand, one.HideVersion = true, true, true
	one.Writer, one.ErrWriter = io.Discard, io.Discard
	one.OnUsageError = func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err }
	one.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	return one
}

// guard is put in the arguments that the library would change: it stops at a single dash,
// without a word on what comes after, and removes the spaces around the others. No
// argument can have this character.
const guard = "\x00"

// quotedGuard is how the errors of the library show it.
const quotedGuard = `\x00`

func kept(args []string) []string {
	list := slices.Clone(args)
	for i, one := range list {
		switch {
		case one != "-" && strings.TrimSpace(one) == one:
		case len(one) > 1 && strings.HasPrefix(one, "-"):
			list[i] = one + guard
		default:
			list[i] = guard + one + guard
		}
	}
	return list
}

func taken(arg string) string { return strings.Trim(arg, guard) }
