// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// inGroup plans blocks with an engine of a group.
func (l *lab) inGroup(group *Group, blocks ...string) *Plan {
	l.Helper()
	configuration := l.load(blocks...)
	engine := group.NewEngine(l.Context(), nil)
	configuration.Engine = engine
	plan, diags := New(configuration, l.store, l.connect)
	if diags.HasErrors() {
		engine.Close()
		l.Fatal(diags)
	}
	l.Cleanup(func() { l.check(plan.Close()) })
	return plan
}

func newGroup(t *testing.T, limit int) *Group {
	group := NewGroup()
	group.Limit(limit)
	t.Cleanup(group.Close)
	return group
}

// writers is a machine that counts those that change it at the same time.
type writers struct {
	transport.Machine
	*crowd
}

func (w writers) Do(request agent.Request) (*resource.Object, error) {
	if request.Operation == agent.Write {
		w.enter(request.Operation)
		defer w.leave()
	}
	return w.Machine.Do(request)
}

// TestGroupOfPlans changes machines from two plans: at the same time when they are not
// the same ones, and one after the other otherwise.
func TestGroupOfPlans(t *testing.T) {
	for _, tt := range []struct {
		name         string
		same         bool
		limit, count int
	}{
		{"two machines", false, 0, 2},
		{"one machine", true, 0, 1},
		{"one operation at a time", false, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			group, crowd := newGroup(t, tt.limit), &crowd{}
			var plans []*Plan
			var labs []*lab
			for i := range 2 {
				l := newLab(t)
				l.wrap = func(machine transport.Machine) transport.Machine { return writers{machine, crowd} }
				address := fmt.Sprintf("m%d", i)
				if tt.same {
					address = "m"
				}
				l.remote(address)
				var blocks []string
				for j := range 5 {
					blocks = append(blocks, fmt.Sprintf("resource \"file\" \"f%[1]d\" {\n  host = host.web\n  path = \"/f%[1]d\"\n  content = \"a\"\n}\n", j))
				}
				plans, labs = append(plans, l.inGroup(group, append(blocks, host("web", address))...)), append(labs, l)
			}
			crowd.expect(agent.Write, tt.count)
			errs := make([]error, 2)
			each(2, func(i int) { errs[i] = labs[i].try(plans[i]) })
			if err := errors.Join(errs...); err != nil {
				t.Fatal(err)
			}
			if crowd.peak != tt.count {
				t.Errorf("got %d changes at the same time, want %d", crowd.peak, tt.count)
			}
		})
	}
}

// TestInterruptionOfAGroup interrupts the changes of a plan: they end, and another plan
// of the group does not start its own ones.
func TestInterruptionOfAGroup(t *testing.T) {
	group := newGroup(t, 0)
	if group.interrupt() {
		t.Error("got something to wait for, before any change")
	}
	first, second := newLab(t), newLab(t)
	one := first.inGroup(group, first.file("a", "a", "1", ""), first.file("b", "b", "1", ""))
	other := second.inGroup(group, second.file("a", "a", "1", ""))
	var done []string
	err := one.Apply(func(change *Change) {
		done = append(done, change.Address)
		if !group.interrupt() {
			t.Error("got nothing to wait for during a change")
		}
	})
	if err == nil || !strings.Contains(err.Error(), "interrupted: changes not made: 1") || !slices.Equal(done, []string{"file.a"}) {
		t.Errorf("got %v after %v", err, done)
	}
	if err := second.try(other); !errors.Is(err, errStopped) {
		t.Errorf("got %v, want %v", err, errStopped)
	}
	second.wantNoFile("a")
}

// interrupting is a machine that interrupts the command while it is changed, once the
// other plan waits for it.
type interrupting struct {
	transport.Machine
	change func()
}

func (m interrupting) Do(request agent.Request) (*resource.Object, error) {
	if request.Operation == agent.Write {
		m.change()
	}
	return m.Machine.Do(request)
}

// TestInterruptionOfWhatWaitsForAMachine interrupts a plan while the change of another
// one waits for the same machine: this change is not made.
func TestInterruptionOfWhatWaitsForAMachine(t *testing.T) {
	group := newGroup(t, 0)
	first, second := newLab(t), newLab(t)
	started, writes := make(chan struct{}), 0
	wrap := func(machine transport.Machine) transport.Machine {
		return interrupting{machine, func() {
			writes++
			close(started)
			// The other change is under way too, and waits.
			time.Sleep(300 * time.Millisecond)
			group.interrupt()
		}}
	}
	first.wrap, second.wrap = wrap, wrap
	first.remote("m")
	second.remote("m")
	plans := []*Plan{first.inGroup(group, motd, host("web", "m")), second.inGroup(group, motd, host("web", "m"))}
	errs := make([]error, 2)
	each(2, func(i int) {
		if i == 1 {
			<-started
		}
		errs[i] = []*lab{first, second}[i].try(plans[i])
	})
	if errs[0] != nil || errs[1] == nil || !strings.Contains(errs[1].Error(), "interrupted: changes not made: 1") || writes != 1 {
		t.Errorf("got %v after %d changes", errs, writes)
	}
}
