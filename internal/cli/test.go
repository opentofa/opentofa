// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// test runs the tests of the configuration of a directory. It reaches no host but
// the machines given with -machine, on which it applies the tests that say so.
func test(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("test")
	sshConfig, machines := addSSHConfig(flags), addMachines(flags)
	directory, verbose := "", flags.Bool("verbose", false)
	addTestDirectory(flags, &directory)
	var files []string
	flags.Func("filter", func(path string) error {
		files = append(files, filepath.Clean(path))
		return nil
	})
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	from.sshConfig = *sshConfig
	if from.sshConfig != "" && len(machines) == 0 {
		return usageError(stderr, "-ssh-config is only for the machines given with -machine")
	}
	tests, diags := config.LoadTestsIn(from.dir, directory)
	failed := func(diags hcl.Diagnostics) int { return report(stderr, &config.Config{Files: tests.Files}, diags) }
	if diags.HasErrors() {
		return failed(diags)
	}
	if len(files) > 0 {
		here := func(one *config.Test) string { return filepath.Join(from.dir, directory, one.File) }
		for _, path := range files {
			if !slices.ContainsFunc(tests.List, func(one *config.Test) bool { return here(one) == path }) {
				return failure(stderr, fmt.Errorf("-filter=%s names no file of tests: they are in %s", path, filepath.Join(from.dir, directory)))
			}
		}
		tests.List = slices.DeleteFunc(tests.List, func(one *config.Test) bool { return !slices.Contains(files, here(one)) })
	}
	tests.Give(from.inputs, from.values)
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
		if tested := one.Tested(); *verbose && tested != nil {
			if code := printTo(stdout, one.File+" "+one.Name+" evaluates:\n"+evaluated(tested, viewOf(stdout).sensitive)); code != ExitOK {
				return code
			}
		}
		if passed && one.Applied() && hold != nil && !hold.Interrupted() {
			from.trial = &trial{test: one, machines: machines, hold: hold, verbose: *verbose}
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

// evaluated writes the values of what a test evaluated.
func evaluated(tested *config.Config, reveals bool) string {
	show := plan.ShowValue
	if reveals {
		show = plan.ShowWhole
	}
	var text strings.Builder
	write := func(address string, value cty.Value) {
		text.WriteString("  " + harmless(address) + " = " + strings.ReplaceAll(harmless(show(value)), "\n", "\n  ") + "\n")
	}
	for _, address := range slices.Sorted(maps.Keys(tested.Resources)) {
		write(address, tested.Resources[address].Value)
	}
	for _, address := range slices.Sorted(maps.Keys(tested.Actions)) {
		write(address, tested.Actions[address].Value)
	}
	for _, name := range slices.Sorted(maps.Keys(tested.Outputs)) {
		if one := tested.Outputs[name]; one.Sensitive && !reveals {
			text.WriteString("  output." + name + " = (sensitive value)\n")
		} else {
			write("output."+name, one.Value)
		}
	}
	return text.String()
}
