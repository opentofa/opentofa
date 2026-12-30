// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"sync/atomic"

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
	sshConfig, parallelism := addSSHConfig(flags), addParallelism(flags)
	out := flags.String("out")
	asJSON := flags.Bool("json", false)
	options := addOptions(flags)
	flags.BoolVar(&options.Destroy, "destroy")
	addReplace(flags, options)
	addTarget(flags, &options.Choice)
	addRefresh(flags, options)
	addWaves(flags, options)
	detailed := flags.Bool(detailedOption.name, false)
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	if options.Destroy && options.RefreshOnly {
		return usageError(stderr, "plan takes either -destroy or -refresh-only")
	}
	if problem := checkAddresses(*options); problem != "" {
		return usageError(stderr, problem)
	}
	if problem := checkWaves(flags, *options); problem != "" {
		return usageError(stderr, problem)
	}
	from.options, from.changing, from.tolerant = *options, &atomic.Bool{}, true
	from.sshConfig, from.parallelism, from.out, from.asJSON = *sshConfig, *parallelism, *out, *asJSON
	from.document = viewOf(stderr).document
	if from.document != "" && from.asJSON {
		return usageError(stderr, "-json writes the document on the output, and -json-into in a file: give one of them")
	}
	if code := showPlans(from, stdout, stderr); code != ExitOK || !*detailed || !from.changing.Load() {
		return code
	}
	return changesFound
}

// showPlans shows the plan of a configuration, or those of the units of a stack.
func showPlans(from source, stdout, stderr io.Writer) int {
	if from.out != "" || from.asJSON || from.document != "" {
		list, stack, err := open(from)
		if err != nil {
			return failure(stderr, err)
		}
		if stack != nil && from.unitName == "" {
			return planStack(from, stack, stdout, stderr)
		}
		from = list[0]
		return planOne(from, stdout, stderr, &sync.Map{})
	}
	changing := &sync.Map{}
	return together(from, from.options.Destroy, true, stdout, stderr, func(from source, stdout, stderr io.Writer) int {
		return planOne(from, stdout, stderr, changing)
	})
}

// planOne shows the plan of a configuration, or of a unit. The units that have
// changes to make are changing, by name.
func planOne(from source, stdout, stderr io.Writer, changing *sync.Map) int {
	if from.options.Destroy {
		if nothing, err := nothingToRemove(from); err != nil {
			return failure(stderr, err)
		} else if nothing && from.out == "" && !from.asJSON && from.document == "" {
			return printTo(stdout, "Nothing to remove.\n")
		}
		// It is made before the removal of the units that this one depends on.
		changing = &sync.Map{}
	}
	if from.aside != "" {
		return from.leave(stdout)
	}
	var missing *errNotApplied
	if err := from.fill(); errors.As(err, &missing) && from.unchosen {
		return from.leaveUnchosen(stdout)
	} else if errors.As(err, &missing) && from.out == "" && !from.asJSON && from.document == "" {
		changing.Store(from.unit.Name, true)
		from.tellChanges()
		return printTo(stdout, paint(stdout, yellow, "Not planned:")+" "+missing.Error()+".\n")
	} else if err != nil {
		return failure(stderr, err)
	}
	if from.unit != nil {
		for _, name := range from.unit.Dependencies {
			if _, ok := changing.Load(name); ok {
				if code := printTo(stdout, "Planned with the outputs of the last apply of unit."+name+", which has changes to make.\n"); code != ExitOK {
					return code
				}
			}
		}
	}
	saved, _, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	changes, code := makePlan(from.options.Plan, from.options.Recalls(), from, saved, stdout, stderr)
	if code != ExitOK {
		return code
	}
	if from.unit != nil && !changes.Empty() && !from.options.RefreshOnly {
		changing.Store(from.unit.Name, true)
	}
	if err := changes.Close(); err != nil {
		return failure(stderr, err)
	}
	return from.complete(changes, stderr)
}

// agents are those that are sent to the machines, the ones of this program when it
// is nil. The tests have their own.
var agents fs.FS

// connector returns what reaches the machines.
func (s source) connector() transport.Connector {
	return transport.Connector{SSHConfig: s.sshConfig, Agents: agents}
}

// addOptions adds the options that tell which plan is made.
func addOptions(flags *flagSet) *plan.Options {
	options := &plan.Options{}
	flags.BoolVar(&options.RefreshOnly, "refresh-only")
	addChoice(flags, &options.Choice)
	return options
}

// addRefresh adds the option that takes the state for what is there.
func addRefresh(flags *flagSet, options *plan.Options) {
	flags.add([]string{"refresh"}, not(&options.NoRefresh), true)
}

// planner makes a plan, as plan.New does.
type planner func(*config.Config, *state.Store, plan.Connect) (*plan.Plan, hcl.Diagnostics)

// makePlan computes and shows the plan of a configuration. The plan is nil when
// the exit code is not ExitOK, and must be closed otherwise. To recall takes the
// objects of the providers as they are, when no change of them is planned.
func makePlan(planned planner, recall bool, from source, store *state.Store, stdout, stderr io.Writer) (*plan.Plan, int) {
	tellWorkspace(store, stderr)
	recorded, err := store.Read()
	if err != nil {
		return nil, failure(stderr, err)
	}
	sum, err := recorded.Sum()
	if err != nil {
		return nil, failure(stderr, err)
	}
	installed, remote := registry.NewInstalled(from.dir), remoteOutputs
	if from.saved != nil {
		if err := from.saved.CheckState(recorded); err != nil {
			return nil, failure(stderr, err)
		}
		installed, remote = registry.NewInstalledAs(from.saved.Locks), from.saved.RemoteOutputs
	}
	var engine *plan.Engine
	if from.group != nil {
		engine = from.group.NewEngine(context.Background(), installed)
	} else {
		engine = plan.NewEngine(context.Background(), installed)
		engine.Limit(from.parallelism)
	}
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
	engine.ReadRemoteStates(remote)
	connector := from.connector()
	engine.OpenTunnels(connector.Tunnel)
	engine.SendProviders(connector.Send, progressOf(stderr))
	if from.saved != nil {
		// What the plan left stays as it is, even if the machine is back.
		engine.SetAside(append([]plan.Away{}, from.saved.Away...))
	} else if from.tolerant {
		engine.SetAside(nil)
	}
	engine.Choose(from.options.Choice, from.several)
	engine.Replace(from.options.Replace)
	engine.FromState(from.options.NoRefresh)
	configuration, diags := engine.Load(func() (*config.Config, hcl.Diagnostics) { return from.load(engine) })
	if diags.HasErrors() {
		return nil, report(stderr, configuration, diags)
	}
	changes, planDiags := planned(configuration, store, connector.Connect)
	if code := report(stderr, configuration, append(diags, planDiags...)); code != ExitOK {
		return nil, code
	}
	planning = true
	if from.gaps != nil && from.options.Choice != nil && from.stack != nil && !changes.Empty() {
		if reason := from.gaps.refusal(from); reason != "" {
			_ = changes.Close()
			return nil, failure(stderr, errors.New(reason))
		}
	}
	err = changes.Roll(from.options.Wave, from.options.MaxFailures)
	if err == nil && from.saved != nil {
		err = from.saved.Check(changes)
	}
	messages := stdout
	if from.asJSON {
		messages = stderr
	} else if err == nil {
		var text strings.Builder
		show := changes.Show
		if viewOf(stdout).sensitive {
			show = changes.ShowAll
		}
		if err = show(&text); err == nil {
			tellPlan(stdout, changes)
			_, err = io.WriteString(quiet(stdout), paintPlan(stdout, text.String()))
		}
	}
	if err == nil && (from.out != "" || from.keep != nil) {
		var saved *plan.Saved
		if saved, err = changes.Save(store.Home(), sum, installed.Locks()); err == nil {
			saved.Commit = from.commit()
			if from.keep != nil {
				from.keep(saved)
			}
		}
		if err == nil && from.out != "" {
			err = savePlan(saved, saved.Clear, from.out, messages, stderr)
		}
	}
	if err == nil && from.asJSON {
		err = describePlan(changes, stdout)
	}
	if err == nil && from.document != "" {
		var text []byte
		if text, err = changes.Describe(); err == nil {
			err = os.WriteFile(from.document, append(text, '\n'), 0o600)
		}
	}
	if err != nil {
		_ = changes.Close()
		return nil, failure(stderr, err)
	}
	// A state that only changes its form is written by the apply too.
	if !changes.Empty() || store.Converts() {
		from.tellChanges()
	}
	return changes, ExitOK
}

// tellPlan writes the events of a plan.
func tellPlan(stdout io.Writer, changes *plan.Plan) {
	list := changes.Entries(false)
	for _, one := range list {
		tellChange(stdout, linePlanned, one)
	}
	tellSummary(stdout, "plan", strings.TrimSpace(changes.Summary()), list)
}

// describePlan writes a plan as JSON.
func describePlan(changes *plan.Plan, stdout io.Writer) error {
	text, err := changes.Describe()
	if err == nil {
		_, err = stdout.Write(append(text, '\n'))
	}
	return err
}
