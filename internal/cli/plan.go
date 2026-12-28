// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// showPlan shows what apply would change, without changing anything.
func showPlan(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("plan")
	sshConfig := addSSHConfig(flags)
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	from.sshConfig = *sshConfig
	changes, code := makePlan(from, state.NewStore(from.dir), stdout, stderr)
	if code != ExitOK {
		return code
	}
	if err := changes.Close(); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}

// makePlan computes and shows the plan of a configuration. The plan is nil when
// the exit code is not ExitOK, and must be closed otherwise.
func makePlan(from source, store *state.Store, stdout, stderr io.Writer) (*plan.Plan, int) {
	configuration, diags := from.load()
	if diags.HasErrors() {
		return nil, report(stderr, configuration, diags)
	}
	changes, planDiags := plan.New(configuration, store, transport.Connector{SSHConfig: from.sshConfig}.Connect)
	if code := report(stderr, configuration, append(diags, planDiags...)); code != ExitOK {
		return nil, code
	}
	if err := changes.Show(stdout); err != nil {
		_ = changes.Close()
		return nil, ExitError
	}
	return changes, ExitOK
}
