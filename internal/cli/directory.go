// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// startedIn is the directory that -chdir gave, empty for none. What is shown to be typed
// again starts from where the command was typed.
var startedIn string

// inDirectory returns a command to type, for a directory that was given from the working
// one, or for the working one when it is empty.
func inDirectory(dir, command string) string {
	if dir = fromStart(dir); dir == "" || dir == "." {
		return "tofa " + command
	}
	return "tofa " + shellWord("-chdir="+harmless(dir)) + " " + command
}

// fromStart returns a path as it is from where the command was typed.
func fromStart(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(startedIn, path)
}

var shellSafe = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// shellWord returns a word as a shell takes it.
func shellWord(text string) string {
	if shellSafe.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// unexpected refuses an argument that a command does not take. For a directory, it tells
// the command to type.
func unexpected(flags *flagSet, argument string, stderr io.Writer) int {
	if isDirectory(argument) {
		return usageError(stderr, givenDirectory(flags, argument))
	}
	if flags.name == "destroy" {
		return usageError(stderr, "destroy takes no saved plan: tofa plan -destroy -out=FILE saves one, and tofa apply FILE makes its changes")
	}
	return usageError(stderr, fmt.Sprintf("unexpected argument %q", argument))
}

// givenDirectory tells how to work on the directory that is one of the arguments.
func givenDirectory(flags *flagSet, dir string) string {
	return fmt.Sprintf("%s takes no directory. To work on %s: %s", flags.name, harmless(dir), inDirectory(dir, flags.without(dir)))
}

// addressLike is what the start of an address looks like.
var addressLike = regexp.MustCompile(`^[\w-]+\.[\w-]`)

// directoryAmong returns the first argument that is a directory and cannot be the address
// of a resource, and is empty when there is none.
func directoryAmong(flags *flagSet) string {
	for _, one := range flags.Args() {
		if isDirectory(one) && (strings.ContainsRune(one, filepath.Separator) || !addressLike.MatchString(one)) {
			return one
		}
	}
	return ""
}
