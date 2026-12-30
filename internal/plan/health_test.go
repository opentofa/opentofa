// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
)

// healthy declares a health check of each machine.
func (r *rolling) healthy(more string) string {
	text := ""
	for _, name := range slices.Sorted(maps.Keys(r.roots)) {
		text += "action \"health_check\" \"" + name + "\" {\n  host = host." + name + "\n  command = \"well\"\n  " + more + "\n}\n"
	}
	return text
}

// unwell makes the health checks of some machines fail, a number of times.
func (r *rolling) unwell(times int, names ...string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	left := map[string]int{}
	for _, name := range names {
		left[name] = times
	}
	r.fails = func(name string, request agent.Request) error {
		r.mutex.Lock()
		defer r.mutex.Unlock()
		if request.Type == "health_check" && left[name] > 0 {
			left[name]--
			return errors.New("it does not answer")
		}
		return nil
	}
}

// ran returns the commands that the machines were asked since the last call.
func (r *rolling) ran() []string {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	runs := r.runs
	r.runs = nil
	return runs
}

func (r *rolling) pending() []string {
	r.Helper()
	return slices.Sorted(maps.Keys(r.saved().Pending))
}

// TestHealthChecksEndAWave has each check wait for all the machines of its wave, and the
// next wave wait for the checks.
func TestHealthChecksEndAWave(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	plan := r.roll(2, "0", append(r.files("1", 2), r.healthy(""))...)
	r.wantShown(plan, "action.health_check.a on a: run\n  after the changes, and before the next wave\n  tried every 1s for 1m0s\n  command: well\n", "health checks before the next ones: 3 (action.health_check.a, action.health_check.b, action.health_check.c)")
	if got := r.described(plan).Waves.HealthChecks; len(got) != 3 {
		t.Errorf("got the checks %v, want three", got)
	}
	var mutexed []string
	r.fails = func(name string, request agent.Request) error {
		if request.Operation == agent.Write || request.Operation == agent.Run {
			r.mutex.Lock()
			mutexed = append(mutexed, string(request.Operation)+" "+name)
			r.mutex.Unlock()
		}
		return nil
	}
	_, err := r.changed(plan)
	r.check(err)
	for _, group := range [][]string{mutexed[:4], mutexed[4:6], mutexed[6:8], mutexed[8:]} {
		slices.Sort(group)
	}
	if got := strings.Join(mutexed, ", "); got != "write a, write a, write b, write b, run a, run b, write c, write c, run c" {
		t.Errorf("got %s", got)
	}
	r.same(r.roll(2, "0", append(r.files("1", 2), r.healthy(""))...), nil, nil, nil)
}

// TestUnhealthyMachineStopsTheWaves has a check that fails: the next wave does not start, and
// the check is still to be done.
func TestUnhealthyMachineStopsTheWaves(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	blocks := append(r.files("1", 1), r.healthy("tries = 1"))
	r.unwell(1, "b")
	got, err := r.changed(r.roll(2, "0", blocks...))
	wantErrors(t, err, "action.health_check.b: the machine is not well after 1 tries in 0 seconds: it does not answer", "wave 1 of 2: 1 of its 2 machines failed, and at most 0 may, so the next waves were not started: b")
	if !slices.Equal(got, []string{"a", "b"}) || !slices.Equal(r.pending(), []string{"action.health_check.b"}) {
		t.Errorf("got the changes of %v, and %v to do", got, r.pending())
	}
	plan := r.roll(2, "0", blocks...)
	r.same(plan, nil, []string{"file.c0: create", "action.health_check.b: run", "action.health_check.c: run"}, nil)
	r.wantShown(plan, "still to do since the last apply")
	_, err = r.changed(plan)
	r.check(err)
	if len(r.pending()) > 0 {
		t.Errorf("got %v to do", r.pending())
	}

	// Within the limit, the next wave starts, and it is still a failure.
	r = newRolling(t, "a", "b", "c")
	r.unwell(1, "b")
	got, err = r.changed(r.roll(2, "1", blocks...))
	wantErrors(t, err, "so the next waves were started: b")
	if !slices.Equal(got, []string{"a", "b", "c"}) || !slices.Equal(r.pending(), []string{"action.health_check.b"}) {
		t.Errorf("got the changes of %v, and %v to do", got, r.pending())
	}
}

func TestTriesOfAHealthCheck(t *testing.T) {
	for _, tt := range []struct {
		name, settings string
		fails, want    int
		told           string
	}{
		{"succeeds at last", "tries = 3", 2, 3, ""},
		{"no more tries", "tries = 2", 5, 2, "not well after 2 tries in 1 seconds"},
		{"no more time", "timeout = 2", 5, 2, "not well after 2 tries in 1 seconds"},
		{"no time for the delay", "timeout = 5\n  delay = 5", 5, 1, "not well after 1 tries in 0 seconds"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRolling(t, "a")
			plan := r.roll(0, "0", append(r.files("1", 1), r.healthy(tt.settings))...)
			r.unwell(tt.fails, "a")
			_, err := r.changed(plan)
			if tt.told == "" && err != nil {
				t.Error(err)
			} else if tt.told != "" {
				wantErrors(t, err, tt.told)
			}
			if got := len(r.ran()); got != tt.want {
				t.Errorf("got %d tries, want %d", got, tt.want)
			}
		})
	}
}

// TestWhatAsksForAHealthCheck has each kind of change of a machine ask for its health check,
// and what only changes the state not.
func TestWhatAsksForAHealthCheck(t *testing.T) {
	r := newRolling(t, "a", "b")
	health := r.healthy("tries = 1")
	restart := "action \"command\" \"restart\" {\n  host = host.a\n  command = \"restart\"\n  triggered_by = [file.a]\n}\n"
	onA, onB := at("a", "a", `"1"`, ""), at("b", "b", `"1"`, "")
	_, err := r.changed(r.roll(0, "0", onA, onB, restart, health))
	r.check(err)
	if got := r.ran(); len(got) != 3 || got[0] != "a: restart" {
		t.Errorf("got %v, want the action before the checks", got)
	}

	// Only the machine that changes is checked, also when an action alone is left to do.
	r.fails = func(_ string, request agent.Request) error {
		if request.Type == "command" {
			return errors.New("no")
		}
		return nil
	}
	changed := at("a", "a", `"2"`, "")
	_, err = r.changed(r.roll(0, "0", changed, onB, restart, health))
	wantErrors(t, err, "action.command.restart: no")
	r.fails = nil
	plan := r.roll(0, "0", changed, onB, restart, health)
	r.same(plan, nil, []string{"action.command.restart: run", "action.health_check.a: run"}, nil)
	// An action alone keeps that the check is to be done.
	r.unwell(1, "a")
	_, err = r.changed(plan)
	wantErrors(t, err, "action.health_check.a: ")
	if got := r.pending(); !slices.Equal(got, []string{"action.health_check.a"}) {
		t.Errorf("got %v to do, want the check", got)
	}
	_, err = r.changed(r.roll(0, "0", changed, onB, restart, health))
	r.check(err)

	// A removal, then a new name, which changes nothing on the machine.
	r.same(r.roll(0, "0", changed, restart, health), nil, []string{"file.b: delete", "action.health_check.b: run"}, nil)
	renamed := strings.Replace(onB, `"file" "b"`, `"file" "other"`, 1)
	r.same(r.roll(0, "0", changed, renamed, restart, health), nil, []string{"file.other: rename"}, nil)

	// tofa run does it alone.
	run := r.load(changed, onB, restart, health, r.hosts())
	alone, diags := RunAction("action.health_check.b")(run, r.store, r.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	defer func() { r.check(alone.Close()) }()
	r.ran()
	r.check(r.try(alone))
	if got := r.ran(); !slices.Equal(got, []string{"b: well"}) {
		t.Errorf("got %v", got)
	}
}

func TestInvalidHealthChecks(t *testing.T) {
	r := newRolling(t, "a")
	check := func(more string) string {
		return "action \"health_check\" \"a\" {\n  host = host.a\n  command = \"well\"\n  " + more + "\n}\n"
	}
	for more, want := range map[string]string{
		"triggered_by = [file.a]":            "has no triggered_by",
		"privileged = true\n  rollback = 30": "has no rollback",
		"on_delete = true":                   "has no on_delete",
		"tries = 0":                          "1 or more",
		"every = 1":                          "has no argument \"every\"",
	} {
		_, diags := r.planned(New, nil, at("a", "a", `"1"`, ""), check(more))
		wantDetail(t, diags, want)
	}
	_, diags := r.planned(New, nil, at("a", "a", `"1"`, "depends_on = [action.health_check.a]"), check(""))
	wantDetail(t, diags, "file.a cannot come after action.health_check.a")
}

// TestInterruptionOfAHealthCheck interrupts the command between two tries: the check does not
// last, and is still to be done.
func TestInterruptionOfAHealthCheck(t *testing.T) {
	r := newRolling(t, "a", "b")
	blocks := append(r.files("1", 1), r.healthy("delay = 60\n  timeout = 600"))
	plan := r.roll(1, "100%", blocks...)
	r.fails = func(_ string, request agent.Request) error {
		if request.Operation == agent.Run {
			plan.engine.group.interrupt()
			return errors.New("not yet")
		}
		return nil
	}
	started := time.Now()
	got, err := r.changed(plan)
	wantErrors(t, err, "interrupted: changes not made: 3")
	if time.Since(started) > 30*time.Second || !slices.Equal(got, []string{"a"}) || !slices.Equal(r.pending(), []string{"action.health_check.a"}) {
		t.Errorf("got the changes of %v after %s, and %v to do", got, time.Since(started), r.pending())
	}
}

func TestBlocksOfInstances(t *testing.T) {
	got := blocksOf([]string{`action.health_check.web["a.b[0]"]`, `action.health_check.web["c"]`, `module.m["x"].action.health_check.web[0]`, "action.health_check.db"})
	if want := []string{"action.health_check.web", `module.m["x"].action.health_check.web`, "action.health_check.db"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRemovalKeepsTheChecksOfTheOthers removes one machine out of two that have a check to do.
func TestRemovalKeepsTheChecksOfTheOthers(t *testing.T) {
	r := newRolling(t, "a", "b")
	blocks := append(r.files("1", 1), r.healthy("tries = 1"))
	r.unwell(1, "a", "b")
	_, err := r.changed(r.roll(0, "0", blocks...))
	wantErrors(t, err, "action.health_check.a: ", "action.health_check.b: ")
	r.choice = &Choice{Hosts: []string{"a"}}
	plan, diags := r.planned(Destroy, nil, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	_, err = r.changed(plan)
	r.check(err)
	if got := r.pending(); !slices.Contains(got, "action.health_check.b") {
		t.Errorf("got %v to do, want the check of b", got)
	}
	r.choice = nil
	plan, diags = r.planned(Destroy, nil, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	_, err = r.changed(plan)
	r.check(err)
	if got := r.pending(); len(got) > 0 {
		t.Errorf("got %v to do on machines that are removed", got)
	}
}

// TestActionKeepsTheCheckToDo has an action as the only change: the check that it asks for
// stays to do when it fails.
func TestActionKeepsTheCheckToDo(t *testing.T) {
	r := newRolling(t, "a")
	blocks := []string{at("a", "a", `"1"`, ""), "action \"command\" \"restart\" {\n  host = host.a\n  command = \"restart\"\n  triggered_by = [file.a]\n}\n"}
	r.breaksActions("command")
	_, err := r.changed(r.roll(0, "0", blocks...))
	wantErrors(t, err, "action.command.restart: ")
	r.unwell(1, "a")
	blocks = append(blocks, r.healthy("tries = 1"))
	_, err = r.changed(r.roll(0, "0", blocks...))
	wantErrors(t, err, "action.health_check.a: ")
	r.same(r.roll(0, "0", blocks...), nil, []string{"action.health_check.a: run"}, nil)
}

// breaksActions makes the actions of a type fail.
func (r *rolling) breaksActions(name string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.fails = func(_ string, request agent.Request) error {
		if request.Type == name {
			return errors.New("no")
		}
		return nil
	}
}
