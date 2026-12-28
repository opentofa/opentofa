// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
)

// validate checks the configuration of a directory without reaching any
// host.
func validate(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("validate")
	err := flags.parse(args)
	switch {
	case errors.Is(err, errHelp):
		return printTo(stdout, usage)
	case err != nil:
		return usageError(stderr, err.Error())
	case flags.NArg() > 1:
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", flags.Arg(1)))
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}

	configuration, diags := config.Load(dir)
	if !diags.HasErrors() {
		diags = append(diags, plan.Check(configuration)...)
	}
	if err := hcl.NewDiagnosticTextWriter(stderr, configuration.Files, 80, false).WriteDiagnostics(diags); err != nil {
		return ExitError
	}
	if diags.HasErrors() {
		return ExitError
	}
	return printTo(stdout, "The configuration is valid.\n")
}
