// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// rolling is a fleet whose machines can fail, and that knows what each one was asked.
type rolling struct {
	*fleet
	mutex sync.Mutex
	// fails returns the error of a machine for a request, nil for none.
	fails func(name string, request agent.Request) error
	// runs holds the commands of the actions that the machines were asked, in order, as
	// "machine: command".
	runs []string
}

func newRolling(t *testing.T, names ...string) *rolling {
	r := &rolling{fleet: newFleet(t, names...)}
	r.wrap = func(machine transport.Machine) transport.Machine {
		root := machine.(*agent.Server).Root
		for name, one := range r.roots {
			if one == root {
				return rollingMachine{machine, r, name}
			}
		}
		t.Errorf("no machine has the root %s", root)
		return machine
	}
	return r
}

type rollingMachine struct {
	transport.Machine
	fleet *rolling
	name  string
}

// Do runs no command: the machine is only a directory.
func (m rollingMachine) Do(request agent.Request) (*resource.Object, error) {
	m.fleet.mutex.Lock()
	fails := m.fleet.fails
	if request.Operation == agent.Run {
		m.fleet.runs = append(m.fleet.runs, m.name+": "+request.Object.Attributes["command"])
	}
	m.fleet.mutex.Unlock()
	if fails != nil {
		if err := fails(m.name, request); err != nil {
			return nil, err
		}
	}
	if request.Operation == agent.Run {
		return nil, nil
	}
	return m.Machine.Do(request)
}

// breaks makes the changes of some machines fail.
func (r *rolling) breaks(names ...string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.fails = func(name string, request agent.Request) error {
		if request.Operation == agent.Write && slices.Contains(names, name) {
			return errors.New("it is broken")
		}
		return nil
	}
}

// files declares files of each machine, whose content is a version.
func (r *rolling) files(version string, count int) []string {
	var blocks []string
	for _, name := range slices.Sorted(maps.Keys(r.roots)) {
		for i := range count {
			blocks = append(blocks, at(name, fmt.Sprintf("%s%d", name, i), `"`+version+`"`, ""))
		}
	}
	return blocks
}

// roll plans blocks in waves, for the machines that answer.
func (r *rolling) roll(size int, limit string, blocks ...string) *Plan {
	r.Helper()
	plan, diags := r.planned(New, nil, blocks...)
	if diags.HasErrors() {
		r.Fatal(diags)
	}
	allowed, err := ParseLimit(limit)
	r.check(err)
	r.check(plan.Roll(size, allowed))
	return plan
}

// changed makes the changes of a plan, and returns the names of the hosts of those that
// were made, with the error.
func (r *rolling) changed(plan *Plan) ([]string, error) {
	r.Helper()
	unlock, err := r.store.Lock()
	r.check(err)
	hosts := map[string]bool{}
	err = plan.Apply(func(change *Change) { hosts[change.Host] = true })
	r.check(unlock())
	return slices.Sorted(maps.Keys(hosts)), err
}

func wantErrors(t *testing.T, err error, want ...string) {
	t.Helper()
	for _, one := range want {
		if err == nil || !strings.Contains(err.Error(), one) {
			t.Errorf("got %v, want %q in it", err, one)
		}
	}
}

func TestParseLimit(t *testing.T) {
	for text, want := range map[string]Limit{"0": {}, "2": {Number: 2}, "20%": {Percent: 20}, "0%": {}, "100%": {Percent: 100}} {
		if got, err := ParseLimit(text); err != nil || got != want {
			t.Errorf("%s: got %+v (%v), want %+v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "%", "-1", "101%", "1.5", "a few", "-5%"} {
		if got, err := ParseLimit(text); err == nil {
			t.Errorf("%q: got %+v, want an error", text, got)
		}
	}
}

func TestMaxFailures(t *testing.T) {
	six := []string{"a", "b", "c", "d", "e", "f"}
	tests := []struct {
		name   string
		size   int
		limit  string
		broken []string
		// want holds the machines that are changed.
		want []string
		told string
		stop bool
	}{
		{"none by default", 2, "0", []string{"a"}, []string{"b"}, "wave 1 of 3: 1 of its 2 machines failed, and at most 0 may, so the next waves were not started: a", true},
		{"as many as allowed", 2, "1", []string{"a", "c"}, []string{"b", "d", "e", "f"}, "wave 2 of 3: 1 of its 2 machines failed, as at most 1 may, so the next waves were started: c", false},
		{"one more", 3, "1", []string{"a", "b"}, []string{"c"}, "wave 1 of 2: 2 of its 3 machines failed, and at most 1 may, so the next waves were not started: a, b", true},
		{"in the last wave", 3, "1", []string{"a", "e", "f"}, []string{"b", "c", "d"}, "wave 2 of 2: 2 of its 3 machines failed, and at most 1 may: e, f", true},
		{"a share", 4, "25%", []string{"b"}, []string{"a", "c", "d", "e", "f"}, "1 of its 4 machines failed, as at most 25% may", false},
		{"more than a share", 4, "24%", []string{"b"}, []string{"a", "c", "d"}, "1 of its 4 machines failed, and at most 24% may", true},
		// A quarter of the two last machines is less than one.
		{"a share of a small wave", 4, "25%", []string{"e"}, []string{"a", "b", "c", "d", "f"}, "wave 2 of 2: 1 of its 2 machines failed, and at most 25% may: e", true},
		{"all of them", 2, "100%", []string{"a", "b"}, []string{"c", "d", "e", "f"}, "2 of its 2 machines failed, as at most 100% may", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRolling(t, six...)
			// Each machine has several changes, and only counts once.
			plan := r.roll(tt.size, tt.limit, r.files("1", 3)...)
			r.breaks(tt.broken...)
			got, err := r.changed(plan)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got the changes of %v, want %v", got, tt.want)
			}
			wantErrors(t, err, tt.told, "it is broken")
			if errors.Is(err, ErrWaveFailed) != tt.stop {
				t.Errorf("got %v, want too many failures: %t", err, tt.stop)
			}
		})
	}
}

// TestLostMachineCountsAsFailed loses machines while they are changed.
func TestLostMachineCountsAsFailed(t *testing.T) {
	for limit, want := range map[string][]string{"0": {"b"}, "1": {"b", "c"}} {
		r := newRolling(t, "a", "b", "c")
		plan := r.roll(2, limit, r.files("1", 1)...)
		r.fails = func(name string, request agent.Request) error {
			if name == "a" && request.Operation == agent.Write {
				return &transport.Unreachable{Lost: true, Err: errors.New("the connection is lost")}
			}
			return nil
		}
		got, err := r.changed(plan)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got the changes of %v, want %v", limit, got, want)
		}
		wantErrors(t, err, "1 of its 2 machines failed", "the connection is lost")
	}
}

// TestSkippedMachineCountsAsFailed has a machine whose change needs the one that fails.
func TestSkippedMachineCountsAsFailed(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d")
	blocks := []string{at("a", "a", `"1"`, ""), at("b", "b", `"1"`, "depends_on = [file.a]"), at("c", "c", `"1"`, ""), at("d", "d", `"1"`, "depends_on = [file.b]")}
	plan := r.roll(2, "1", blocks...)
	r.breaks("a")
	got, err := r.changed(plan)
	if len(got) > 0 {
		t.Errorf("got the changes of %v, want none", got)
	}
	wantErrors(t, err, "2 of its 2 machines failed", "a, b")

	// It is allowed, and what needs it in the next wave is not made either.
	r = newRolling(t, "a", "b", "c", "d")
	plan = r.roll(2, "2", blocks...)
	r.breaks("a")
	if got, err = r.changed(plan); !slices.Equal(got, []string{"c"}) {
		t.Errorf("got the changes of %v (%v), want c", got, err)
	}
}

// TestObjectThatFailsStopsTheWaves has the object of a provider, which is on no machine.
func TestObjectThatFailsStopsTheWaves(t *testing.T) {
	o := newObjects(t)
	o.remote("a")
	onB := o.remote("b")
	plan, diags := o.planned(New, false, on("a", ""), on("b", ""), thing("x", "name = \"x\""))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.check(plan.Roll(1, Limit{Percent: 100}))
	// The provider can no longer write it.
	o.check(os.RemoveAll(o.dir))
	err := o.try(plan)
	wantErrors(t, err, "wave 1 of 2: test_thing.x failed, and no machine counts for it, so the next waves were not started")
	o.wantExists(onB, false)
}

func TestWavesAreShown(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	for limit, want := range map[string]string{
		"0":   "Waves: a, b | c.\n  the next ones are not started when a machine of a wave fails\n",
		"1":   "  the next ones are not started when more than 1 of the machines of a wave fail\n",
		"50%": "  the next ones are not started when more than 50% of the machines of a wave fail\n",
	} {
		plan := r.roll(2, limit, r.files("1", 1)...)
		r.wantShown(plan, want)
		if got := r.described(plan).Waves; got == nil || fmt.Sprint(got.Hosts) != "[[a b] [c]]" || got.MaxFailures != limit {
			t.Errorf("got %+v, want the waves and the limit %s", got, limit)
		}
	}
	plan := r.roll(0, "0", r.files("1", 1)...)
	if text := r.shown(plan); strings.Contains(text, "Waves") || r.described(plan).Waves != nil {
		t.Errorf("got waves in:\n%s", text)
	}
}

// TestWavesOfWhatDoesNotChange has a machine without any change, whose resources come
// after one of a later wave.
func TestWavesOfWhatDoesNotChange(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	blocks := func(version string) []string {
		return []string{at("a", "a", `"`+version+`"`, ""), at("b", "b", `"`+version+`"`, ""), at("c", "c", `"1"`, "depends_on = [file.b]")}
	}
	_, err := r.changed(r.roll(0, "0", blocks("1")...))
	r.check(err)
	got, err := r.changed(r.roll(1, "0", blocks("2")...))
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got the changes of %v (%v), want a and b", got, err)
	}
}

// TestWavesOfSomeMachines has a machine that cannot be reached and others that are left out:
// they are in no wave, and do not count as failures.
func TestWavesOfSomeMachines(t *testing.T) {
	r := newRolling(t, "a", "b", "c", "d", "e")
	r.labels = map[string]string{}
	for _, name := range []string{"a", "b", "c", "e"} {
		r.labels[name] = `site = "paris"`
	}
	r.choice = &Choice{Labels: map[string][]string{"site": {"paris"}}}
	r.on("a", "c", "d", "e")
	plan := r.roll(2, "0", r.files("1", 1)...)
	r.wantShown(plan, "Waves: a, c | e.")
	got, err := r.changed(plan)
	r.check(err)
	if want := []string{"a", "c", "e"}; !slices.Equal(got, want) {
		t.Errorf("got the changes of %v, want %v", got, want)
	}
}

// TestWavesOneChangeAtATime has one change at a time in a wave: a health check that is tried
// again keeps no other one from ending.
func TestWavesOneChangeAtATime(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	r.limit = 1
	crowd, wrap := &crowd{}, r.wrap
	r.wrap = func(machine transport.Machine) transport.Machine { return counted{wrap(machine), crowd} }
	plan := r.roll(2, "0", append(r.files("1", 2), r.healthy("tries = 2"))...)
	r.unwell(1, "a", "c")
	crowd.peak = 0
	got, err := r.changed(plan)
	r.check(err)
	if len(got) != 3 || crowd.peak != 1 {
		t.Errorf("got the changes of %v, %d at the same time", got, crowd.peak)
	}
	if tried := r.ran(); len(tried) != 5 {
		t.Errorf("got the tries %v, want two of a and c, and one of b", tried)
	}
}
