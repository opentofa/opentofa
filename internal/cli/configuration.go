// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// parse parses the options of a command. The command ends with the code when ok is false.
func parse(flags *flagSet, args []string, stdout, stderr io.Writer) (code int, ok bool) {
	switch err := flags.parse(args); {
	case errors.Is(err, errHelp):
		return printTo(stdout, usage), false
	case err != nil:
		return usageError(stderr, err.Error()), false
	}
	return ExitOK, true
}

// parseArguments parses the options of a command that takes between least and most
// arguments.
func parseArguments(flags *flagSet, args []string, least, most int, missing string, stdout, stderr io.Writer) (code int, ok bool) {
	switch code, ok = parse(flags, args, stdout, stderr); {
	case !ok:
		return code, false
	case flags.NArg() < least:
		return usageError(stderr, missing), false
	case flags.NArg() > most:
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", flags.Arg(most))), false
	}
	return ExitOK, true
}

// report writes the diagnostics with the source they point to, and returns
// the exit code.
func report(stderr io.Writer, configuration *config.Config, diags hcl.Diagnostics) int {
	if err := hcl.NewDiagnosticTextWriter(stderr, configuration.Files, 80, false).WriteDiagnostics(diags); err != nil {
		return ExitError
	}
	if diags.HasErrors() {
		return ExitError
	}
	return ExitOK
}
