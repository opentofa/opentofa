// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// trial is a test that is applied on disposable machines.
type trial struct {
	test     *config.Test
	machines map[string]config.Machine
	hold     *plan.Hold
	// verbose shows the plans.
	verbose bool
	// loaded is the configuration of the last plan.
	loaded *config.Config
}

func (t *trial) load(engine config.Engine) (*config.Config, hcl.Diagnostics) {
	loaded, diags := t.test.Load(engine, t.machines)
	t.loaded = loaded
	return loaded, diags
}

// addMachines adds the option that names the disposable machines of a test, by name
// of host.
func addMachines(flags *flagSet) map[string]config.Machine {
	machines := map[string]config.Machine{}
	flags.Func("machine", func(text string) error {
		// The key of an instance may have a sign too; an address has none.
		i := strings.LastIndex(text, "=")
		if i < 1 {
			return errors.New("a machine is given as HOST=[USER@]ADDRESS[:PORT]")
		}
		name := strings.TrimPrefix(text[:i], "host.")
		if _, ok := machines[name]; ok {
			return fmt.Errorf("host.%s already has a machine", name)
		}
		machine, err := parseMachine(text[i+1:])
		machines[name] = machine
		return err
	})
	return machines
}

func parseMachine(text string) (machine config.Machine, err error) {
	if i := strings.LastIndex(text, "@"); i >= 0 {
		if machine.User, text = text[:i], text[i+1:]; machine.User == "" {
			return machine, errors.New("the user of the machine is empty")
		}
	}
	machine.Address = strings.Trim(text, "[]")
	// An address of IPv6 has several colons: with a port, it is between brackets.
	if strings.HasPrefix(text, "[") && !strings.HasSuffix(text, "]") || strings.Count(text, ":") == 1 {
		address, port, err := net.SplitHostPort(text)
		if err != nil {
			return machine, err
		}
		machine.Address = address
		if machine.Port, err = strconv.Atoi(port); err != nil || machine.Port < 1 || machine.Port > 65535 {
			return machine, errors.New("the port of a machine is a whole number from 1 to 65535")
		}
	}
	if machine.Address == "" {
		return machine, errors.New("the address of the machine is empty")
	}
	return machine, nil
}

// run applies the test, plans again, checks its assertions and removes all it made,
// whatever happened. It tells whether all went well. Its state is a temporary one,
// with a key of its own.
func (t *trial) run(from source, stdout, stderr io.Writer) bool {
	dir, err := os.MkdirTemp("", "tofa-test-")
	if err != nil {
		failure(stderr, err)
		return false
	}
	remove := func() { _ = os.RemoveAll(dir) }
	defer remove()
	defer plan.BeforeInterruption(remove)()
	saved := state.NewStore(dir, filepath.Join(dir, "key.txt"))
	unlock, err := lock(saved, stderr)
	if err != nil {
		failure(stderr, err)
		return false
	}
	defer unlock()

	// What cannot be shown any more must not keep the changes from being undone.
	tell := func(text string) { _ = printTo(stdout, text) }
	tell(fmt.Sprintf("%s %s: applied on %s\n", t.test.File, t.test.Name, t.where()))
	passed := t.apply(from, saved, tell, stderr)
	done := t.hold.Undo()
	defer done()
	return t.destroy(from, saved, tell, stderr) && passed
}

// where names the machines.
func (t *trial) where() string {
	var list []string
	for _, name := range slices.Sorted(maps.Keys(t.machines)) {
		list = append(list, t.machines[name].Address+" (host."+name+")")
	}
	return strings.Join(list, ", ")
}

func (t *trial) apply(from source, saved *state.Store, tell func(string), stderr io.Writer) bool {
	if !t.change(plan.New, false, from, saved, tell, stderr) || t.hold.Interrupted() {
		return false
	}
	var shown strings.Builder
	again, code := makePlan(plan.New, false, from, saved, &shown, stderr)
	if code != ExitOK {
		return false
	}
	passed := again.Empty()
	if !passed {
		tell(shown.String())
		failure(stderr, errors.New("the second plan still has changes to make: the configuration never settles"))
	}
	// The plan may have read values that the configuration did not have at first.
	loaded, diags := t.loaded.Again()
	if !diags.HasErrors() {
		diags = append(diags, t.test.Judge(loaded)...)
	}
	passed = report(stderr, loaded, diags) == ExitOK && passed
	if err := again.Close(); err != nil {
		failure(stderr, err)
		passed = false
	}
	return passed
}

// change makes the changes of a plan.
func (t *trial) change(planned planner, recall bool, from source, saved *state.Store, tell func(string), stderr io.Writer) bool {
	var shown strings.Builder
	changes, code := makePlan(planned, recall, from, saved, &shown, stderr)
	if code != ExitOK {
		return false
	}
	if t.verbose {
		tell(shown.String())
	}
	err := changes.Apply(func(change *plan.Change) { tell(fmt.Sprintf("  %s: %s done\n", change.Address, change.Action)) })
	if err = errors.Join(err, changes.Close()); err != nil {
		failure(stderr, err)
	}
	return err == nil
}

// destroy removes what the test made, and tells what it could not remove: the state
// that knows it does not stay.
func (t *trial) destroy(from source, saved *state.Store, tell func(string), stderr io.Writer) bool {
	recorded, err := saved.Read()
	if err != nil {
		failure(stderr, err)
		return false
	}
	if countOf(recorded) == 0 {
		return true
	}
	passed := t.change(plan.Destroy, true, from, saved, tell, stderr)
	if recorded, err = saved.Read(); err != nil {
		failure(stderr, err)
		return false
	}
	left := slices.Sorted(maps.Keys(recorded.Resources))
	left = append(left, slices.Sorted(maps.Keys(recorded.Objects))...)
	if len(left) > 0 {
		failure(stderr, fmt.Errorf("the test could not remove what it made: make these machines again before another test. Left: %s", strings.Join(left, ", ")))
		return false
	}
	return passed
}
