// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"slices"
	"strings"
)

// helpWidth is the number of columns of the help.
const helpWidth = 80

// longestName is the length of the longest option that has its meaning on the same line.
const longestName = 28

// globalOptions are those that come before the name of a command.
func globalOptions() []option {
	return []option{
		{"chdir", "DIR", "go to this directory before anything else: all the other paths start from it"},
		{"help", "", "show this help or, after the name of a command, the one of the command"},
		{"version", "", "show the version"},
		{"no-color", "", "show no color, even on a terminal; it can also follow the name of a command"},
		installOption, uninstallOption,
	}
}

// overview is the help of tofa itself.
func overview() string {
	var text strings.Builder
	text.WriteString("Usage: tofa [global options] COMMAND [options] [arguments]\n")
	for _, group := range groups() {
		text.WriteString("\n" + group.title + ":\n")
		for _, one := range group.commands {
			writeEntry(&text, one.name, 12, one.summary)
		}
	}
	text.WriteString("\nGlobal options, before the name of the command:\n")
	writeOptions(&text, globalOptions(), "")
	text.WriteString("\nFor the help of a command: tofa COMMAND -help\n")
	return text.String()
}

// group is a part of the commands, under a title.
type group struct {
	title    string
	commands []*command
}

// groups returns the commands as the help shows them.
func groups() []group {
	list := []group{{title: "Main commands"}, {title: "All other commands"}, {title: "Commands that tofu does not have"}}
	for _, one := range commands() {
		at := 1
		switch {
		case one.main:
			at = 0
		case one.isOwn():
			at = 2
		}
		list[at].commands = append(list[at].commands, one)
	}
	return list
}

// isOwn tells whether tofu does not have a command.
func (c *command) isOwn() bool {
	return slices.Contains([]string{"completion", "discover", "docs", "history", "push", "run"}, c.name)
}

// ownOptions returns the options of a command of tofu that tofu does not have, and the other
// ones.
func (c *command) ownOptions() (own, others []option) {
	names := []string{"allow-unsigned", "host", "label", "machine", "max-failures", "ssh-config", "unit", "wave"}
	if c.name == "init" {
		// Other commands of tofu have them.
		names = append(names, "plan", "platform")
	}
	for _, one := range c.allOptions() {
		if !c.isOwn() && slices.Contains(names, one.name) {
			own = append(own, one)
		} else {
			others = append(others, one)
		}
	}
	return own, others
}

// help is what -help shows of a command.
func (c *command) help() string {
	var text strings.Builder
	text.WriteString("Usage: " + c.synopsis() + "\n\n" + wrap(sentence(c.summary), "  "))
	for _, paragraph := range c.description {
		text.WriteString("\n" + wrap(paragraph, "  "))
	}
	if len(c.subcommands) > 0 {
		text.WriteString("\nSubcommands:\n")
		for _, one := range c.subcommands {
			writeEntry(&text, one.word(), 16, one.summary)
		}
	}
	text.WriteString("\nOptions:\n")
	own, others := c.ownOptions()
	writeOptions(&text, others, "\n")
	if len(own) > 0 {
		text.WriteString("\nOptions that tofu does not have:\n")
		writeOptions(&text, own, "\n")
	}
	if len(c.examples) > 0 {
		text.WriteString("\nExamples:\n")
		for _, one := range c.examples {
			text.WriteString("  " + one.line + "\n" + wrap(one.text, "      "))
		}
	}
	return text.String()
}

// synopsis is the form of the command line of a command.
func (c *command) synopsis() string {
	text := "tofa [global options] " + c.name
	if c.run == nil {
		return text + " SUBCOMMAND"
	}
	if c.arguments != "" {
		return text + " " + c.arguments
	}
	return text + " [options]"
}

// allOptions are the options of a command, with those that every one has.
func (c *command) allOptions() []option {
	list := slices.Concat(c.options, c.idle, commonOptions())
	if c.documents {
		list = append(list, option{"json-into", "FILE", "write this JSON in a file, beside what is shown"})
	}
	if c.lines {
		list = append(list,
			option{"json", "", "write what the command tells as JSON, one object on each line"},
			option{"json-into", "FILE", "write it in this file, beside what is shown"})
	}
	return list
}

func (o option) String() string {
	before, value, after := o.parts()
	return before + value + after
}

// parts returns what is around the value of an option, and the word that stands for it.
func (o option) parts() (before, value, after string) {
	switch {
	case o.value == "":
		return "-" + o.name, "", ""
	case strings.Contains(o.value, "="):
		// The shell takes the quotes away.
		return "-" + o.name + " '", o.value, "'"
	}
	return "-" + o.name + "=", o.value, ""
}

// writeOptions writes options in the order of their names, with a text before each one.
func writeOptions(text *strings.Builder, list []option, between string) {
	width := 0
	for _, one := range list {
		if length := len(one.String()); length <= longestName {
			width = max(width, length)
		}
	}
	for _, one := range slices.SortedStableFunc(slices.Values(list), func(a, b option) int { return strings.Compare(a.name, b.name) }) {
		text.WriteString(between)
		writeEntry(text, one.String(), width, sentence(one.text))
	}
}

// writeEntry writes a name, then what it means in a column of its own, on the next
// line when the name is too long for this.
func writeEntry(text *strings.Builder, name string, width int, meaning string) {
	lines := wrap(meaning, strings.Repeat(" ", width+4))
	if len(name) > width {
		text.WriteString("  " + name + "\n" + lines)
		return
	}
	fmt.Fprintf(text, "  %-*s  %s", width, name, strings.TrimLeft(lines, " "))
}

// wrap cuts a text into lines, which all start with the same margin.
func wrap(text, margin string) string {
	var wrapped strings.Builder
	line := margin
	for _, word := range strings.Fields(text) {
		if len(line) > len(margin) && len(line)+1+len(word) > helpWidth {
			wrapped.WriteString(line + "\n")
			line = margin
		}
		if len(line) > len(margin) {
			line += " "
		}
		line += word
	}
	return wrapped.String() + line + "\n"
}

// sentence gives a summary its capital letter and its final point.
func sentence(summary string) string {
	return strings.ToUpper(summary[:1]) + summary[1:] + "."
}
