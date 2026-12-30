// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"embed"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// scripts are those of the shells, without the table of the commands. The one of bash
// and the one of zsh share common.sh.
//
//go:embed completion
var scripts embed.FS

// shells are those that have a script.
var shells = []string{"bash", "zsh", "fish"}

// The kinds of values that the scripts complete, besides lists of words with commas.
const (
	anyValue     = "any"
	anyFile      = "files"
	anyDirectory = "directories"
)

// kinds gives what completes a word of the usage. For the others, nothing is known
// without reading the files of the user.
var kinds = map[string]string{
	"DIR": anyDirectory, "TARGET": anyDirectory, "FILE": anyFile, "PLAN": anyFile, "PATH": anyFile,
	"SHELL": strings.Join(shells, ","), "OS_ARCH": "linux_amd64,linux_arm64,darwin_amd64,darwin_arm64",
}

// showCompletion writes the script that completes the command line in a shell.
func showCompletion(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("completion")
	if code, ok := parse(flags, args, stderr); !ok {
		return code
	}
	if flags.NArg() != 1 || !slices.Contains(shells, flags.Arg(0)) {
		return usageError(stderr, "completion needs one of these shells: "+strings.Join(shells, ", "))
	}
	script, err := completion(flags.Arg(0))
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, script)
}

// completion returns the script of a shell, which never runs tofa: it has the table of
// the commands.
func completion(shell string) (string, error) {
	script, err := scripts.ReadFile("completion/" + shell)
	if err != nil {
		return "", err
	}
	common, err := scripts.ReadFile("completion/common.sh")
	if err != nil {
		return "", err
	}
	var table strings.Builder
	addEntry(&table, shell, "", globalOptions(), "", commands())
	addCommands(&table, shell, commands())
	whole := strings.Replace(string(script), "@COMMON@\n", string(common), 1)
	return strings.Replace(whole, "@TABLE@\n", table.String(), 1), nil
}

func addCommands(table *strings.Builder, shell string, list []*command) {
	for _, one := range list {
		addEntry(table, shell, one.name, one.allOptions(), one.arguments, one.subcommands)
		addCommands(table, shell, one.subcommands)
	}
}

// addEntry adds to a table what can follow the name of a command, as lines that have a
// type, a name, a kind of value and a text.
func addEntry(table *strings.Builder, shell, name string, options []option, usage string, subcommands []*command) {
	var lines []string
	add := func(kind, name, value, text string) {
		if shell == "bash" {
			// It shows no text.
			text = ""
		}
		lines = append(lines, strings.Join([]string{kind, name, value, text}, "|"))
	}
	for _, one := range subcommands {
		add("subcommand", one.word(), "", one.summary)
	}
	for _, one := range options {
		value := ""
		if one.value != "" && one.value != isFalse {
			value = kindOf(one.value)
		}
		add("option", one.name, value, one.text)
	}
	for i, one := range positions(usage) {
		// The last one may stand for all the next ones.
		position, value := strconv.Itoa(i), strings.TrimSuffix(one, "...")
		if value != one {
			position = "..."
		}
		add("argument", position, kindOf(value), "")
	}
	if shell == "fish" {
		fmt.Fprintf(table, "        case %s\n            printf '%%s\\n'", quotedFish(name))
		for _, line := range lines {
			table.WriteString(" \\\n                " + quotedFish(line))
		}
		table.WriteString("\n")
		return
	}
	fmt.Fprintf(table, "    %s)\n        about=(\n", quotedShell(name))
	for _, line := range lines {
		table.WriteString("            " + quotedShell(line) + "\n")
	}
	table.WriteString("        )\n        ;;\n")
}

// positions returns the arguments of a usage.
func positions(usage string) (arguments []string) {
	for _, word := range strings.Fields(strings.ReplaceAll(usage, " | ", "|")) {
		if word != "[options]" {
			arguments = append(arguments, strings.Trim(word, "[]"))
		}
	}
	return arguments
}

// kindOf returns what completes a value, given by its words in the usage.
func kindOf(usage string) string {
	kind := anyValue
	for word := range strings.SplitSeq(usage, "|") {
		// A file completes the directories too.
		if found := kinds[word]; found != "" && kind != anyFile {
			kind = found
		}
	}
	return kind
}

// quotedShell returns a text that bash and zsh take as it is.
func quotedShell(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

func quotedFish(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}
