// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"
	"slices"
	"strings"
	"testing"
)

// allCommands returns the commands with their subcommands.
func allCommands() []*command {
	var all []*command
	for _, one := range commands() {
		all = append(append(all, one), one.subcommands...)
	}
	return all
}

// TestHelpTellsEveryOption compares the options that each command parses with
// those that its help and its manual page tell.
func TestHelpTellsEveryOption(t *testing.T) {
	defer func() { whenParsed = nil }()
	for _, one := range allCommands() {
		t.Run(one.name, func(t *testing.T) {
			var parsed []string
			whenParsed = func(flags *flagSet) {
				if flags.name != "tofa" {
					parsed = append(parsed, flags.names()...)
				}
			}
			stdout, stderr := run(t, ExitOK, "", append(strings.Fields(one.name), "-help")...)
			if stdout != one.help() || stderr != "" {
				t.Errorf("got %q and %q, want the help of the command", stdout, stderr)
			}
			var told []string
			for _, option := range slices.Concat(one.allOptions(), one.refused) {
				if option.name != "help" {
					told = append(told, option.name)
				}
			}
			for _, option := range legacyOptions {
				if !slices.Contains(told, option.name) {
					told = append(told, option.name)
				}
			}
			slices.Sort(told)
			if !slices.Equal(parsed, told) {
				t.Errorf("the command has the options %q, and its table has %q", parsed, told)
			}
		})
	}
}

func TestHelpTellsEveryGlobalOption(t *testing.T) {
	defer func() { whenParsed = nil }()
	parsed, told := []string{"help"}, []string{}
	whenParsed = func(flags *flagSet) {
		parsed = append(parsed, flags.names()...)
	}
	run(t, ExitOK, "", "-help")
	for _, option := range globalOptions() {
		told = append(told, option.name)
	}
	slices.Sort(parsed)
	slices.Sort(told)
	if !slices.Equal(parsed, told) {
		t.Errorf("tofa has the options %q, and its table has %q", parsed, told)
	}
}

func TestCommandsAreDescribed(t *testing.T) {
	seen := map[string]bool{}
	for _, one := range allCommands() {
		if seen[one.name] {
			t.Errorf("%s is there twice", one.name)
		}
		seen[one.name] = true
		if one.summary == "" || strings.HasSuffix(one.summary, ".") || len(one.description) == 0 {
			t.Errorf("%s: it needs a summary without a final point, and a description", one.name)
		}
		if one.run == nil && len(one.subcommands) == 0 {
			t.Errorf("%s does nothing", one.name)
		}
		for line := range strings.Lines(one.help()) {
			if len(strings.TrimRight(line, "\n")) > helpWidth && !strings.HasPrefix(line, "Usage: ") {
				t.Errorf("%s: %q is too long", one.name, line)
			}
		}
	}
	for _, one := range commands() {
		if !strings.Contains(overview(), "\n  "+one.name+" ") {
			t.Errorf("tofa -help does not tell about %s", one.name)
		}
	}
}

func TestMisuseTellsTheUsageOfTheCommand(t *testing.T) {
	stdout, stderr := run(t, ExitError, "", "plan", "-unknown")
	if want := "tofa: flag provided but not defined: -unknown\n\nUsage: tofa [global options] plan [options]\nFor more help: tofa plan -help\n"; stdout != "" || stderr != want {
		t.Errorf("got %q and %q, want %q", stdout, stderr, want)
	}
}

// findIn returns the command of a list that a command line names, nil for none, and what
// follows its name.
func findIn(list []*command, args []string) (found *command, left []string) {
	_ = newFlags("test").parse(args, branches(list, func(one *command, args []string) { found, left = one, args })...)
	return found, left
}

func TestSubcommands(t *testing.T) {
	done := ""
	action := func(name string) action {
		return func(args []string, _ io.Reader, _, _ io.Writer) int {
			done = name + ":" + strings.Join(args, ",")
			return ExitOK
		}
	}
	list := []*command{
		{name: "one", run: action("one"), subcommands: []*command{{name: "one list", run: action("list")}}},
		{name: "group", alone: 7, subcommands: []*command{{name: "group add", run: action("add")}}},
	}
	for line, want := range map[string]string{
		"one": "one:", "one dir": "one:dir", "one list": "list:", "one list a b": "list:a,b", "one ./list": "one:./list", "group add x": "add:x",
	} {
		found, left := findIn(list, strings.Fields(line))
		if found == nil || found.do(left, strings.NewReader(""), io.Discard, io.Discard) != ExitOK || done != want {
			t.Errorf("%s: got %q, want %q", line, done, want)
		}
	}
	var stderr strings.Builder
	found, left := findIn(list, []string{"group", "other"})
	if code := found.do(left, strings.NewReader(""), io.Discard, &stderr); code != 7 || !strings.Contains(stderr.String(), `group has no subcommand named "other"`) {
		t.Errorf("got %d and %q", code, stderr.String())
	}
	if found, _ := findIn(list, []string{"other"}); found != nil {
		t.Errorf("got %s, want nothing", found.name)
	}
}

func TestHelpOfNothing(t *testing.T) {
	stdout, stderr := run(t, ExitError, "", "-help", "plam")
	if stdout != "" {
		t.Errorf("got %q, want no help", stdout)
	}
	wantContains(t, stderr, `Did you mean "plan"?`)
}
