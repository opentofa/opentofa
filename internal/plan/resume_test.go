// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

func (r *rolling) wantUnfinished(want ...string) {
	r.Helper()
	if got := slices.Sorted(maps.Keys(r.saved().UnfinishedHosts)); !slices.Equal(got, want) {
		r.Errorf("got %v to finish, want %v", got, want)
	}
}

// changes makes the changes of a plan, and returns the addresses of those that were made, in
// order.
func (r *rolling) changes(plan *Plan) ([]string, error) {
	r.Helper()
	unlock, err := r.store.Lock()
	r.check(err)
	var made []string
	err = plan.Apply(func(change *Change) { made = append(made, change.Address) })
	r.check(unlock())
	return made, err
}

// TestResume stops at the second wave, then goes on: what failed comes first, and what is
// done is not done again.
func TestResume(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d", "e", "f")
	blocks := append(r.files("1", 2), r.healthy("tries = 1"))
	r.breaks("d")
	_, err := r.changes(r.roll(2, "0", blocks...))
	wantErrors(t, err, "wave 2 of 3: 1 of its 2 machines failed")
	r.wantUnfinished("d")

	r.breaks()
	for _, tt := range []struct {
		size  int
		waves string
	}{{2, "[[d] [e f]]"}, {0, "[[d] [e f]]"}, {1, "[[d] [e] [f]]"}} {
		plan := r.roll(tt.size, "0", blocks...)
		r.wantShown(plan, "  first, as the last apply did not finish them: d\n")
		if got := r.described(plan).Waves; fmt.Sprint(got.Hosts) != tt.waves || !slices.Equal(got.Unfinished, []string{"d"}) {
			t.Errorf("waves of %d: got %+v, want %s", tt.size, got, tt.waves)
		}
	}
	r.ran()
	made, err := r.changes(r.roll(0, "0", blocks...))
	r.check(err)
	if len(made) != 9 || !slices.Equal(made[:3], []string{"file.d0", "file.d1", "action.health_check.d"}) {
		t.Errorf("got the changes %v, want those of d first", made)
	}
	if got := r.ran(); len(got) != 3 || got[0] != "d: well" {
		t.Errorf("got the checks %v, want d, then e and f", got)
	}
	r.wantUnfinished()
	if plan := r.roll(2, "0", blocks...); !plan.Empty() || r.shown(plan) != "No changes: the machines match the configuration.\n" {
		t.Errorf("got:\n%s", r.shown(plan))
	}
}

// TestUnhealthyMachineComesFirst has a machine that was changed and never well: nothing else
// is changed before it is, with or without waves.
func TestUnhealthyMachineComesFirst(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	blocks := append(r.files("1", 1), r.healthy("tries = 1"))
	r.unwell(3, "b")
	_, err := r.changes(r.roll(2, "0", blocks...))
	wantErrors(t, err, "action.health_check.b: ")
	r.wantUnfinished("b")
	for _, size := range []int{0, 1} {
		made, err := r.changes(r.roll(size, "0", blocks...))
		wantErrors(t, err, "so the next waves were not started: b", "changes not made because of a failure: 2")
		if len(made) > 0 {
			t.Errorf("got the changes %v before b is well", made)
		}
		r.wantUnfinished("b")
	}
	// A new version is what repairs it: its check comes after it, and before the others.
	made, err := r.changes(r.roll(0, "0", append(r.files("2", 1), r.healthy("tries = 1"))...))
	r.check(err)
	if len(made) != 6 || !slices.Equal(made[:2], []string{"file.b0", "action.health_check.b"}) {
		t.Errorf("got the changes %v, want those of b first", made)
	}
	r.wantUnfinished()
}

// TestUnfinishedMachineIsCheckedAgain has a machine whose change failed, and then is no longer
// declared: what it did is unknown, and the check tells whether it is well.
func TestUnfinishedMachineIsCheckedAgain(t *testing.T) {
	r := newRolling(t, "a", "b")
	health := r.healthy("tries = 1")
	r.breaks("a")
	_, err := r.changes(r.roll(1, "0", at("a", "a", `"1"`, ""), at("b", "b", `"1"`, ""), health))
	wantErrors(t, err, "file.a: it is broken")
	plan := r.roll(1, "0", at("b", "b", `"1"`, ""), health)
	r.same(plan, nil, []string{"file.b: create", "action.health_check.a: run", "action.health_check.b: run"}, nil)
	r.breaks()
	made, err := r.changes(plan)
	r.check(err)
	if len(made) != 3 || made[0] != "action.health_check.a" {
		t.Errorf("got the changes %v, want the check of a first", made)
	}

	// Without any check, nothing is left to do for it.
	r = newRolling(t, "a", "b")
	r.breaks("a")
	_, err = r.changes(r.roll(1, "0", at("a", "a", `"1"`, "")))
	wantErrors(t, err, "file.a: it is broken")
	r.wantUnfinished("a")
	r.breaks()
	_, err = r.changes(r.roll(0, "0"))
	r.check(err)
	r.wantUnfinished()
}

// TestStateDuringAWave reads the state while a machine is changed, as if the command were
// killed there.
func TestStateDuringAWave(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	seen := map[string]string{}
	r.fails = func(name string, request agent.Request) error {
		if request.Operation == agent.Write {
			// Another command would have its own store.
			saved, err := state.NewStore(r.configuration, filepath.Join(r.configuration, "key.txt")).Read()
			if err != nil {
				return err
			}
			left := fmt.Sprint(slices.Sorted(maps.Keys(saved.UnfinishedHosts)))
			r.mutex.Lock()
			defer r.mutex.Unlock()
			seen[name] = left
		}
		return nil
	}
	_, err := r.changes(r.roll(1, "0", r.files("1", 1)...))
	r.check(err)
	if want := map[string]string{"a": "[a]", "b": "[b]", "c": "[c]"}; !maps.Equal(seen, want) {
		t.Errorf("got %v, want %v", seen, want)
	}
	r.wantUnfinished()
	// Without waves, nothing is kept.
	files := r.files("1", 1)
	files[0] = at("a", "a0", `"2"`, "")
	clear(seen)
	_, err = r.changes(r.roll(0, "0", files...))
	r.check(err)
	if want := map[string]string{"a": "[]"}; !maps.Equal(seen, want) {
		t.Errorf("got %v, want %v", seen, want)
	}
}

// TestUnfinishedMachineThatIsLost has a machine that a change cut from the network: the next
// apply must not do the same to the others.
func TestUnfinishedMachineThatIsLost(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d")
	lose := func(name string, request agent.Request) error {
		if name == "a" && request.Operation == agent.Write {
			return &transport.Unreachable{Lost: true, Err: errors.New("the connection is lost")}
		}
		return nil
	}
	r.fails = lose
	_, err := r.changes(r.roll(1, "0", r.files("1", 1)...))
	wantErrors(t, err, "the connection is lost")
	r.on("b", "c", "d")
	for _, tt := range []struct {
		size  int
		limit string
	}{{0, "0"}, {2, "0"}, {2, "50%"}} {
		plan := r.roll(tt.size, tt.limit, r.files("1", 1)...)
		r.wantShown(plan, "Waves: a | b, c", "  failed, as the last apply did not finish them and they cannot be reached: a\n  so nothing is changed on the other machines\n")
		if got := r.described(plan).Waves.Lost; !slices.Equal(got, []string{"a"}) {
			t.Errorf("got %v lost, want a", got)
		}
		made, err := r.changes(plan)
		wantErrors(t, err, "1 of its 1 machines failed", "tofa state rm host.NAME", "changes not made because of a failure: 3")
		if len(made) > 0 {
			t.Errorf("got the changes %v, want none", made)
		}
		r.wantUnfinished("a")
	}
	// It is allowed to fail: the others are changed, and it is still first once it is back.
	made, err := r.changes(r.roll(2, "1", r.files("1", 1)...))
	wantErrors(t, err, "so the next waves were started: a")
	if len(made) != 3 {
		t.Errorf("got the changes %v, want three", made)
	}
	r.wantUnfinished("a")
	r.on("a", "b", "c", "d")
	r.fails = nil
	r.wantShown(r.roll(1, "0", r.files("2", 1)...), "Waves: a | b | c | d.")
}

// TestUnfinishedMachineThatIsLeftOut chooses other hosts.
func TestUnfinishedMachineThatIsLeftOut(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	r.breaks("a")
	_, err := r.changes(r.roll(1, "0", r.files("1", 1)...))
	wantErrors(t, err, "file.a0: it is broken")
	r.breaks()
	r.choice = &Choice{Hosts: []string{"b"}}
	plan := r.roll(0, "0", r.files("1", 1)...)
	r.wantShown(plan, "Not finished by the last apply in waves, and left out: a.\n")
	_, err = r.changes(plan)
	r.check(err)
	r.wantUnfinished("a")
	plan, diags := r.planned(Destroy, nil, r.files("1", 1)...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	_, err = r.changes(plan)
	r.check(err)
	r.wantUnfinished("a")
}

// TestUnfinishedMachineWithWhatItNeeds has one that needs a machine that was not changed:
// this one is changed with it.
func TestUnfinishedMachineWithWhatItNeeds(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d")
	r.breaks("b")
	_, err := r.changes(r.roll(1, "0", at("b", "b", `"1"`, "")))
	wantErrors(t, err, "file.b: ")
	r.breaks()
	blocks := []string{at("a", "a", `"1"`, ""), at("b", "b", `"1"`, "depends_on = [file.d]"), at("c", "c", `"1"`, ""), at("d", "d", `"1"`, "")}
	plan := r.roll(0, "0", blocks...)
	r.wantShown(plan, "Waves: d, b | a, c.", "did not finish them: b\n")
	made, err := r.changes(plan)
	r.check(err)
	if len(made) != 4 || !slices.Equal(made[:2], []string{"file.d", "file.b"}) {
		t.Errorf("got the changes %v, want d then b first", made)
	}
}

// TestDestroyForgetsWhatIsUnfinished removes all: nothing is left to finish.
func TestDestroyForgetsWhatIsUnfinished(t *testing.T) {
	r := newRolling(t, "a", "b")
	r.breaks("b")
	_, err := r.changes(r.roll(1, "0", r.files("1", 1)...))
	wantErrors(t, err, "file.b0: ")
	plan, diags := r.planned(Destroy, nil, r.files("1", 1)...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	_, err = r.changes(plan)
	r.check(err)
	r.wantUnfinished()
}

// TestFleetStopsAtTheFirstWave changes 500 machines with what breaks them.
func TestFleetStopsAtTheFirstWave(t *testing.T) {
	const count, size = 500, 25
	r := newRolling(t)
	root := t.TempDir()
	for i := range count {
		name := fmt.Sprintf("node%d", i)
		r.remotes[name] = filepath.Join(root, name)
		r.check(os.Mkdir(r.remotes[name], 0o755))
	}
	r.wrap = func(machine transport.Machine) transport.Machine { return rollingMachine{machine, r, "node"} }
	r.unwell(size, "node")
	fleet := fmt.Sprintf(`host "node" {
  count   = %d
  address = "node${count.index}"
}
resource "directory" "root" {
  count = %[1]d
  host  = host.node[count.index]
  path  = "/srv"
}
action "health_check" "node" {
  count   = %[1]d
  host    = host.node[count.index]
  command = "well"
  tries   = 1
}
`, count)
	made := func() int {
		plan := r.roll(size, "10%", fleet)
		done, err := r.changes(plan)
		wantErrors(t, err, "wave 1 of 20: 25 of its 25 machines failed, and at most 10% may")
		if left := len(r.saved().UnfinishedHosts); left != size {
			t.Errorf("got %d machines to finish, want %d", left, size)
		}
		return len(done)
	}
	if got := made(); got != size {
		t.Errorf("got %d changes, want those of the first wave", got)
	}
	// The next apply only looks at them again.
	r.unwell(size, "node")
	if got := made(); got != 0 {
		t.Errorf("got %d changes, want none before the machines are well", got)
	}
}

// TestInterruptionDuringAWave interrupts the command while two machines of the first wave are
// changed: they end, and the next apply only checks them before it goes on.
func TestInterruptionDuringAWave(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d")
	blocks := append(r.files("1", 1), r.healthy("tries = 1"))
	plan := r.roll(2, "100%", blocks...)
	r.fails = func(name string, request agent.Request) error {
		if name == "a" && request.Operation == agent.Write {
			plan.engine.group.interrupt()
		}
		return nil
	}
	_, err := r.changes(plan)
	wantErrors(t, err, "interrupted: changes not made: ")
	for _, name := range r.pending() {
		if name != "action.health_check.a" && name != "action.health_check.b" {
			t.Errorf("got %s to do, want only those of the first wave", name)
		}
	}
	r.fails = nil
	if len(r.ran()) > 0 {
		t.Error("a check was done after the interruption")
	}
	if left := r.saved().UnfinishedHosts; !left["a"] || left["c"] || left["d"] {
		t.Errorf("got %v to finish, want those of the first wave", left)
	}
	made, err := r.changes(r.roll(0, "0", blocks...))
	r.check(err)
	if !slices.Contains(made[:len(made)-4], "action.health_check.a") {
		t.Errorf("got the changes %v, want the check of a before c and d", made)
	}
	r.wantUnfinished()
}

// TestAllowedFailureIsNotFinished has a failure that the limit allows in the first wave: the
// machine is still the first one of the next apply.
func TestAllowedFailureIsNotFinished(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	r.breaks("a")
	made, err := r.changes(r.roll(1, "1", r.files("1", 1)...))
	wantErrors(t, err, "file.a0: it is broken", "so the next waves were started: a")
	if len(made) != 2 {
		t.Errorf("got the changes %v, want those of b and c", made)
	}
	r.wantUnfinished("a")
}
