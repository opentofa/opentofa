// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// view is how a command shows things, which its options tell. The two outputs of a command
// share it: it changes once the command line is parsed.
type view struct {
	// compact shows the summary alone of the warnings, when there is no error.
	compact bool
	// concise leaves out what only tells that the work goes on.
	concise bool
	// eachWarning and eachError show the diagnostics that have the same summary one by one.
	eachWarning, eachError bool
	// sensitive shows the sensitive values.
	sensitive bool
	// unlocked leaves the state without a lock, and lockTimeout is how long to wait for the one
	// of another command.
	unlocked    bool
	lockTimeout time.Duration
	// asksNothing tells that a question is an error.
	asksNothing bool
	// terminal is where the user types, nil without one.
	terminal io.Reader
	// events are the lines of JSON, nil without any: on the output, stdout, or in a file.
	// onlyEvents tells that they come instead of the texts.
	events     *events
	onlyEvents bool
	eventsOut  bool
	eventsFile string
	// document is the file that gets the JSON of a command that writes one document.
	document    string
	closeEvents func() error
	stdout      io.Writer
}

// viewOf returns the view of an output, a new one for an output that has none.
func viewOf(w io.Writer) *view {
	if shown, ok := w.(screen); ok && shown.view != nil {
		return shown.view
	}
	return &view{eachError: true}
}

// isFalse is the value in the help of an option that is true unless it is given.
const isFalse = "false"

// commonOptions are those that every command has.
func commonOptions() []option {
	return []option{
		{"compact-warnings", "", "show the summary alone of the warnings, unless there is an error"},
		{"concise", "", "do not show what only tells that the work goes on"},
		{"consolidate-errors", "", "show only the first of the errors that have the same summary, and how many there are"},
		{"consolidate-warnings", isFalse, "show all the warnings that have the same summary, instead of the first one and how many there are"},
		{"deprecation", "MODULE:WHICH", "changes nothing: tofa has no warning about what is deprecated. WHICH is all, local or none"},
		{"no-color", "", "show no color, even on a terminal"},
		{"help", "", "show this help"},
	}
}

// addCommon adds the options that every command has.
func addCommon(flags *flagSet, shown *view) {
	addNoColor(flags)
	flags.BoolVar(&shown.compact, "compact-warnings")
	flags.BoolVar(&shown.concise, "concise")
	flags.add([]string{"consolidate-errors"}, not(&shown.eachError), true)
	flags.add([]string{"consolidate-warnings"}, not(&shown.eachWarning), true)
	flags.Func("deprecation", func(text string) error {
		switch _, which, _ := strings.Cut(text, ":"); which {
		case "all", "local", "none":
			return nil
		}
		return errors.New("it is module:all, module:local or module:none")
	})
}

// not returns what sets a value to the contrary of the one of an option.
func not(value *bool) func(text string) error {
	return func(text string) error {
		given := false
		err := setBool(&given, text)
		*value = !given
		return err
	}
}

// progress writes what only tells that the work goes on.
func progress(w io.Writer, text string) {
	if !viewOf(w).concise {
		_ = printTo(w, text)
	}
}

// progressOf returns an output for what only tells that the work goes on.
func progressOf(w io.Writer) io.Writer {
	if viewOf(w).concise {
		return io.Discard
	}
	return w
}

// consolidated returns the diagnostics to show: only the first one of those that have the
// same severity and the same summary, unless the options want each one.
func (v *view) consolidated(diags hcl.Diagnostics) hcl.Diagnostics {
	type kind struct {
		severity hcl.DiagnosticSeverity
		summary  string
	}
	var shown hcl.Diagnostics
	first, count := map[kind]int{}, map[kind]int{}
	for _, one := range diags {
		of := kind{one.Severity, one.Summary}
		if one.Severity == hcl.DiagWarning && v.eachWarning || one.Severity == hcl.DiagError && v.eachError {
			shown = append(shown, one)
			continue
		}
		if count[of]++; count[of] == 1 {
			first[of] = len(shown)
			shown = append(shown, one)
		}
	}
	for of, i := range first {
		if more := count[of] - 1; more > 0 {
			one := *shown[i]
			name := "errors"
			if of.severity == hcl.DiagWarning {
				name = "warnings"
			}
			one.Detail = strings.TrimSpace(one.Detail + fmt.Sprintf("\n\n(%d other %s with this summary. To see them all: -consolidate-%s=false)", more, name, name))
			shown[i] = &one
		}
	}
	return shown
}

// report writes the diagnostics with the source they point to, and returns
// the exit code.
func report(stderr io.Writer, configuration *config.Config, diags hcl.Diagnostics) int {
	shown := make(hcl.Diagnostics, len(diags))
	for i, diagnostic := range diags {
		one := *diagnostic
		one.Summary, one.Detail = harmless(one.Summary), harmless(one.Detail)
		shown[i] = &one
	}
	code, view := ExitOK, viewOf(stderr)
	if diags.HasErrors() {
		code = ExitError
	}
	shown = view.consolidated(shown)
	tellDiagnostics(stderr, shown)
	stderr = quiet(stderr)
	if view.compact && code == ExitOK && len(shown) > 0 {
		text := paint(stderr, yellow, "Warnings:") + "\n"
		for _, one := range shown {
			text += "- " + one.Summary + "\n"
		}
		return printTo(stderr, text+"To see them in full, leave -compact-warnings out.\n")
	}
	if err := hcl.NewDiagnosticTextWriter(stderr, configuration.Files, 80, colored(stderr)).WriteDiagnostics(shown); err != nil {
		return ExitError
	}
	return code
}

// harmless replaces the characters of a message that could act on a terminal: a
// provider or a machine may have written it.
func harmless(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			return r
		}
		return '\uFFFD'
	}, text)
}
