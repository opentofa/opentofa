// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// test runs the tests of the configuration of a directory without reaching any
// host.
func test(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("test"), args, stdout, stderr)
	if !ok {
		return code
	}
	if from.unitName != "" {
		return usageError(stderr, "test has no -unit: run it in the directory of the source of the unit, with -chdir")
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "test has no -var: the files of the tests give the values")
	}
	tests, diags := config.LoadTests(from.dir)
	failed := func(diags hcl.Diagnostics) int { return report(stderr, &config.Config{Files: tests.Files}, diags) }
	if diags.HasErrors() {
		return failed(diags)
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	failures := 0
	for _, one := range tests.List {
		diags := one.Run(engine, plan.Check)
		result := paint(stdout, green, "pass")
		if diags.HasErrors() {
			result = paint(stdout, red, "fail")
			failures++
		}
		if code := printTo(stdout, fmt.Sprintf("%s %s: %s\n", one.File, one.Name, result)); code != ExitOK {
			return code
		}
		_ = failed(diags)
	}
	style := green
	if failures > 0 {
		style = red
	}
	if code := printTo(stdout, paint(stdout, style, fmt.Sprintf("Tests: %d passed, %d failed.\n", len(tests.List)-failures, failures))); code != ExitOK {
		return code
	}
	if failures > 0 {
		return ExitError
	}
	return ExitOK
}
