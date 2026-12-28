// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
)

// validate checks the configuration of a directory without reaching any
// host.
func validate(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("validate")
	if code, ok := parseArguments(flags, args, 0, 1, "", stdout, stderr); !ok {
		return code
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	configuration, diags := config.Load(dir, nil)
	if !diags.HasErrors() {
		diags = append(diags, plan.Check(configuration)...)
	}
	if code := report(stderr, configuration, diags); code != ExitOK {
		return code
	}
	return printTo(stdout, "The configuration is valid.\n")
}
