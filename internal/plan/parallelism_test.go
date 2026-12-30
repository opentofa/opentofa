// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// crowd counts the requests that the machines get at the same time. Those of one
// kind wait until a number of them are there, and then go on together.
type crowd struct {
	mutex        sync.Mutex
	inside, peak int
	kind         agent.Operation
	size         int
	waiting      int
	together     chan struct{}
}

func (c *crowd) expect(kind agent.Operation, size int) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.kind, c.size, c.waiting, c.peak, c.together = kind, size, 0, 0, make(chan struct{})
}

func (c *crowd) enter(kind agent.Operation) {
	c.mutex.Lock()
	c.inside++
	c.peak = max(c.peak, c.inside)
	if kind != c.kind {
		c.mutex.Unlock()
		return
	}
	together := c.together
	if c.waiting++; c.waiting == c.size {
		close(together)
		c.waiting, c.together = 0, make(chan struct{})
	}
	c.mutex.Unlock()
	<-together
}

func (c *crowd) leave() {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.inside--
}

type counted struct {
	transport.Machine
	*crowd
}

func (c counted) Do(request agent.Request) (*resource.Object, error) {
	c.enter(request.Operation)
	defer c.leave()
	return c.Machine.Do(request)
}

func TestParallelism(t *testing.T) {
	const count = 20
	tests := []struct {
		name                 string
		limit, reads, writes int
	}{
		{"one by one", 1, 1, 1},
		{"some", 4, 4, 4},
		{"more than usual", count, count, count},
		// The machines are read all at once, and changed ten at a time.
		{"without a limit", 0, count, maxParallel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newObjects(t)
			o.limit = tt.limit
			crowd := &crowd{}
			o.wrap = func(machine transport.Machine) transport.Machine { return counted{machine, crowd} }
			var blocks []string
			for i := range count {
				name := fmt.Sprintf("m%d", i)
				o.remote(name)
				blocks = append(blocks, on(name, ""))
			}
			crowd.expect(agent.Read, tt.reads)
			plan, diags := o.planned(New, false, blocks...)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if crowd.peak != tt.reads {
				t.Errorf("got %d requests at the same time for the plan, want %d", crowd.peak, tt.reads)
			}
			crowd.expect(agent.Write, tt.writes)
			o.apply(plan)
			if crowd.peak != tt.writes {
				t.Errorf("got %d requests at the same time for the changes, want %d", crowd.peak, tt.writes)
			}
		})
	}
}

// TestOneOperationAtATime has changes of all kinds that wait for each other and
// for the values of others: none keeps the only place that another one needs.
func TestOneOperationAtATime(t *testing.T) {
	for _, wave := range []int{0, 1} {
		t.Run(fmt.Sprintf("waves of %d", wave), func(t *testing.T) {
			o := newObjects(t)
			o.limit = 1
			o.remote("a")
			o.remote("b")
			blocks := []string{
				on("a", ""), on("b", "  depends_on = [file.a, action.command.after]\n"),
				"resource \"test_thing\" \"late\" {\n  name = \"late\"\n  depends_on = [file.a]\n}\n",
				"resource \"test_thing\" \"next\" { name = test_thing.late.id }\n",
				"resource \"file\" \"deferred\" {\n  host = host.b\n  path = \"/deferred\"\n  content = test_thing.next.id\n}\n",
				"action \"command\" \"after\" {\n  host = host.me\n  command = \"true\"\n  triggered_by = [file.a]\n}\n",
			}
			plan, diags := o.planned(New, false, blocks...)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			plan.WaveSize = wave
			o.apply(plan)
			o.expect(nil, blocks...)

			plan, diags = o.planned(Destroy, true, blocks...)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			o.apply(plan)
			saved, err := o.store.Read()
			o.check(err)
			if len(managed(saved)) > 0 {
				t.Errorf("got %v, want nothing left", managed(saved))
			}
		})
	}
}

// TestInterruptionStopsWhatWaitsForItsTurn interrupts the apply when a change
// ends: those that were not started are not made.
func TestInterruptionStopsWhatWaitsForItsTurn(t *testing.T) {
	for limit, want := range map[int]int{0: maxParallel, 1: 1} {
		o := newObjects(t)
		o.limit = limit
		plan, diags := o.planned(New, false, "resource \"test_thing\" \"a\" {\n  count = 12\n  name  = \"a${count.index}\"\n}\n")
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		var done []string
		err := plan.Apply(func(change *Change) {
			done = append(done, change.Address)
			plan.engine.group.interrupt()
		})
		slices.Sort(done)
		if err == nil || !strings.Contains(err.Error(), "interrupted: changes not made: ") || len(done) > want {
			t.Errorf("got %v after %v, want at most %d changes", err, done, want)
		}
	}
}

// TestMachinesThatDoNotAnswer has more machines that are off than connections at the same
// time: the one that answers does not wait for the end of theirs.
func TestMachinesThatDoNotAnswer(t *testing.T) {
	defer func(before time.Duration) { answerDelay = before }(answerDelay)
	answerDelay = time.Millisecond
	l := newLab(t)
	answered := make(chan struct{})
	var mutex sync.Mutex
	started := 0
	reached := newMachines(func(host transport.Host) (transport.Machine, error) {
		if host.Local {
			close(answered)
			return l.connect(host)
		}
		mutex.Lock()
		started++
		mutex.Unlock()
		<-answered
		return nil, errors.New("no answer")
	})
	reached.slots = make(chan struct{}, 2)
	var group sync.WaitGroup
	for i := range 20 {
		group.Go(func() {
			if _, err := reached.get(transport.Host{Address: fmt.Sprint(i)}); err == nil {
				t.Error("got a machine that does not answer")
			}
		})
	}
	// They are all there before the one that answers.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		mutex.Lock()
		all := started == 20
		mutex.Unlock()
		if all {
			break
		}
		if time.Now().After(deadline) {
			close(answered)
			t.Fatal("the connections wait for each other")
		}
	}
	if _, err := reached.get(transport.Host{Local: true}); err != nil {
		t.Error(err)
	}
	group.Wait()
	if len(reached.slots)+len(reached.waiting) > 0 {
		t.Error("the places of the connections are not given back")
	}
	l.check(reached.close())
}
