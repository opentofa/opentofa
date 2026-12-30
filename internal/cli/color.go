// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The styles are among the basic ones, which each terminal shows as its user
// chose. They only repeat what the text tells.
const (
	bold    = "\x1b[1m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	// reset ends any style.
	reset = "\x1b[0m"
)

// screen is an output of a command, with the view that its options tell.
type screen struct {
	io.Writer
	colors bool
	view   *view
	// unit is the unit of a stack that writes, empty for none, and isError tells that the
	// output is the one of the errors. said is the line that has no end yet.
	unit    string
	isError bool
	said    *messages
	// quiet tells that what is written has events of its own.
	quiet bool
}

// hasColors tells whether an output shows colors: it is a terminal and nothing disables
// them.
func hasColors(w io.Writer) bool {
	if shown, ok := w.(screen); ok {
		return shown.colors
	}
	file, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	// This is also true of /dev/null, where it does not matter.
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// addNoColor adds the option that disables the colors, which disablesColor reads.
func addNoColor(flags *flagSet) { flags.Bool("no-color", false) }

// disablesColor tells whether the arguments of the command line, before they are
// parsed, have -no-color: a mistake in them is then shown without color too.
func disablesColor(args []string) bool { return has(args, "no-color") }

// has tells whether the arguments of the command line, before they are parsed, have an
// option that takes no value.
func has(args []string, wanted string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		name, value, given := strings.Cut(arg, "=")
		if name != "--"+wanted && name != "-"+wanted {
			return false
		}
		set, err := strconv.ParseBool(value)
		return !given || err == nil && set
	})
}

func colored(w io.Writer) bool {
	shown, ok := w.(screen)
	return ok && shown.colors && (shown.view == nil || !shown.view.onlyEvents)
}

// plain returns an output without its colors.
func plain(w io.Writer) io.Writer {
	if shown, ok := w.(screen); ok {
		shown.colors = false
		return shown
	}
	return w
}

// raw returns what an output writes to.
func raw(w io.Writer) io.Writer {
	if shown, ok := w.(screen); ok {
		return shown.Writer
	}
	return w
}

// paint gives a style to each line of a text, only for an output that shows
// colors. The text must have no character that acts on a terminal.
func paint(w io.Writer, style, text string) string {
	if style == "" || !colored(w) {
		return text
	}
	var painted strings.Builder
	for line := range strings.Lines(text) {
		body, end := strings.CutSuffix(line, "\n")
		if body != "" {
			painted.WriteString(style + body + reset)
		}
		if end {
			painted.WriteString("\n")
		}
	}
	return painted.String()
}
