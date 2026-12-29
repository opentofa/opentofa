// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"io"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// validate checks the configuration of a directory without reaching any
// host.
func validate(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("validate")
	var from source
	addSource(flags, &from)
	if code, ok := parseArguments(flags, args, 0, 1, "", stdout, stderr); !ok {
		return code
	}
	if flags.NArg() == 1 {
		from.dir = flags.Arg(0)
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	configuration, diags := from.load(engine)
	if !diags.HasErrors() {
		diags = append(diags, plan.Check(configuration)...)
	}
	if code := report(stderr, configuration, diags); code != ExitOK {
		return code
	}
	return printTo(stdout, "The configuration is valid.\n")
}
