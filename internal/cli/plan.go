// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"io"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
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
	saved, _, err := store(from.dir)
	if err != nil {
		return failure(stderr, err)
	}
	changes, code := makePlan(plan.New, false, from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	if err := changes.Close(); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}

// planner is plan.New or plan.Destroy.
type planner func(*config.Config, *state.Store, plan.Connect) (*plan.Plan, hcl.Diagnostics)

// makePlan computes and shows the plan of a configuration. The plan is nil when
// the exit code is not ExitOK, and must be closed otherwise. To recall takes the
// objects of the providers as they are, when no change of them is planned.
func makePlan(planned planner, recall bool, from source, store *state.Store, stdout, stderr io.Writer) (*plan.Plan, int) {
	recorded, err := store.Read()
	if err != nil {
		return nil, failure(stderr, err)
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	planning := false
	defer func() {
		if !planning {
			engine.Close()
		}
	}()
	if recall {
		engine.Recall(recorded)
	} else {
		engine.Compare(recorded)
	}
	engine.ReadRemoteStates(remoteOutputs)
	configuration, diags := from.load(engine)
	if diags.HasErrors() {
		return nil, report(stderr, configuration, diags)
	}
	changes, planDiags := planned(configuration, store, transport.Connector{SSHConfig: from.sshConfig}.Connect)
	if code := report(stderr, configuration, append(diags, planDiags...)); code != ExitOK {
		return nil, code
	}
	planning = true
	if err := changes.Show(stdout); err != nil {
		_ = changes.Close()
		return nil, ExitError
	}
	return changes, ExitOK
}
