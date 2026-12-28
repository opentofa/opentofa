// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// showPlan shows what apply would change, without changing anything.
func showPlan(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("plan"), args, stdout, stderr)
	if !ok {
		return code
	}
	_, code = makePlan(from, state.NewStore(from.dir), stdout, stderr)
	return code
}

// makePlan computes and shows the plan of a configuration. The plan is nil when
// the exit code is not ExitOK.
func makePlan(from source, store *state.Store, stdout, stderr io.Writer) (*plan.Plan, int) {
	configuration, diags := from.load()
	if diags.HasErrors() {
		return nil, report(stderr, configuration, diags)
	}
	changes, planDiags := plan.New(configuration, store)
	if code := report(stderr, configuration, append(diags, planDiags...)); code != ExitOK {
		return nil, code
	}
	if err := changes.Show(stdout); err != nil {
		return nil, ExitError
	}
	return changes, ExitOK
}
