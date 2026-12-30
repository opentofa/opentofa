// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// test runs the tests of the configuration of a directory. It reaches no host but
// the machines given with -machine, on which it applies the tests that say so.
func test(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("test")
	sshConfig, machines := addSSHConfig(flags), addMachines(flags)
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	from.sshConfig = *sshConfig
	if from.sshConfig != "" && len(machines) == 0 {
		return usageError(stderr, "-ssh-config is only for the machines given with -machine")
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
	var hold *plan.Hold
	if len(machines) > 0 {
		if !slices.ContainsFunc(tests.List, (*config.Test).Applied) {
			return failure(stderr, errors.New("no test has apply = true: there is nothing to do on the machines"))
		}
		hold = plan.HoldInterruptions(func() {
			_, _ = fmt.Fprintln(stderr, "Interrupted: waiting for the changes under way, then removing what the test made. Interrupt again to stop at once and leave it.")
		})
		defer hold.Release()
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	failures, done := 0, 0
	for _, one := range tests.List {
		diags := one.Run(engine, plan.Check)
		passed := !diags.HasErrors()
		if passed && one.Applied() && hold != nil && !hold.Interrupted() {
			from.trial = &trial{test: one, machines: machines, hold: hold}
			passed = from.trial.run(from, stdout, stderr)
		}
		done++
		result := paint(stdout, green, "pass")
		if !passed {
			result = paint(stdout, red, "fail")
			failures++
		}
		if code := printTo(stdout, fmt.Sprintf("%s %s: %s\n", one.File, one.Name, result)); code != ExitOK {
			return code
		}
		_ = failed(diags)
		if hold != nil && hold.Interrupted() {
			break
		}
	}
	style := green
	if failures > 0 {
		style = red
	}
	if code := printTo(stdout, paint(stdout, style, fmt.Sprintf("Tests: %d passed, %d failed.\n", done-failures, failures))); code != ExitOK {
		return code
	}
	if failures > 0 {
		return ExitError
	}
	return ExitOK
}
