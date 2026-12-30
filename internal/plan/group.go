// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
)

// errStopped reports an apply that an interruption came before.
var errStopped = errors.New("interrupted: nothing was changed")

// errWaited reports a change that waited for its machine when an interruption came: it
// was not started.
var errWaited = errors.New("interrupted")

// Group is what the engines of a command share, when it makes several plans at the
// same time: how much is done at once, the machines, and the interruptions. A signal
// ends the command, but it lets the changes under way end first, whichever plan
// makes them.
type Group struct {
	// requests has room for the connections to the machines, and for the requests too
	// when it is limited. changes has room for the changes, which make requests
	// while they are there.
	requests, changes chan struct{}
	limited           bool
	// waiting has room for the connections that are being opened.
	waiting chan struct{}

	signals chan os.Signal
	// pipes gets the signals of the writes that nobody reads, which only fail
	// then: the output of the command, or a provider that has just ended.
	pipes chan os.Signal
	// hold gets the signals instead of the group, nil when there is none.
	hold *Hold
	// handled is closed once no signal is left to handle.
	handled chan struct{}
	// interrupted is closed by a signal that lets the changes under way end: nothing
	// else starts.
	interrupted chan struct{}

	// mutex protects what follows.
	mutex   sync.Mutex
	engines map[*Engine]bool
	// applying is the number of plans whose changes are being made.
	applying int
	// machines holds who changes a machine, by endpoint.
	machines map[string]*sync.Mutex
	// away holds the machines that cannot be reached.
	away []Away
}

// known returns the machines that cannot be reached, as far as the engines found.
func (g *Group) known() []Away {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return slices.Clone(g.away)
}

func (g *Group) lose(one Away) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.away = append(g.away, one)
}

// NewGroup returns a group, which must be closed after its engines.
func NewGroup() *Group {
	g := &Group{
		requests: make(chan struct{}, maxParallel), changes: make(chan struct{}, maxParallel), waiting: make(chan struct{}, maxWaiting),
		signals: make(chan os.Signal, 1), pipes: make(chan os.Signal, 1), handled: make(chan struct{}), interrupted: make(chan struct{}),
		engines: map[*Engine]bool{}, machines: map[string]*sync.Mutex{},
	}
	signal.Notify(g.pipes, syscall.SIGPIPE)
	if g.hold = holding.Load(); g.hold != nil {
		g.hold.add(g)
		close(g.handled)
		return g
	}
	countGroup(1)
	notify(g.signals)
	go g.handle()
	return g
}

// Limit bounds what is done at the same time, before anything starts: the connections
// and the requests to the machines, then the changes. Without it, the machines are all
// read together, and ten of them are connected to, or changed. With 0, nothing changes.
func (g *Group) Limit(operations int) {
	if operations > 0 {
		g.requests, g.changes, g.limited = make(chan struct{}, operations), make(chan struct{}, operations), true
	}
}

// Parallelism returns the number of changes that can be made at the same time.
func (g *Group) Parallelism() int { return cap(g.changes) }

// Interrupted returns a channel that is closed once nothing must start any more.
func (g *Group) Interrupted() <-chan struct{} { return g.interrupted }

// IsInterrupted tells whether nothing must start any more.
func (g *Group) IsInterrupted() bool {
	select {
	case <-g.interrupted:
		return true
	default:
		return false
	}
}

// Close stops to handle the signals.
func (g *Group) Close() {
	signal.Stop(g.pipes)
	if g.hold != nil {
		g.hold.remove(g)
		return
	}
	countGroup(-1)
	signal.Stop(g.signals)
	close(g.signals)
	<-g.handled
}

func (g *Group) handle() {
	defer close(g.handled)
	received, ok := <-g.signals
	if ok && g.interrupt() {
		_, _ = fmt.Fprintln(os.Stderr, "Interrupted: waiting for the changes under way. Interrupt again to stop at once.")
		received, ok = <-g.signals
	}
	if !ok {
		return
	}
	g.stop()
	// The command ends here, and not with the errors of what was stopped.
	end(received)
}

// stop stops the providers of all the engines.
func (g *Group) stop() {
	g.mutex.Lock()
	engines := slices.Collect(maps.Keys(g.engines))
	g.mutex.Unlock()
	for _, engine := range engines {
		engine.cancel()
	}
	each(len(engines), func(i int) { engines[i].stop() })
}

// stopStarting keeps anything else from starting.
func (g *Group) stopStarting() {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	if !g.IsInterrupted() {
		close(g.interrupted)
	}
}

// interrupt keeps anything else from starting when changes are being made, and tells
// whether there are some: what they do would be lost.
func (g *Group) interrupt() bool {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	if g.applying == 0 {
		return false
	}
	if !g.IsInterrupted() {
		close(g.interrupted)
	}
	return true
}

// begin tells that a plan starts to make its changes, until the returned function is
// called. It refuses after an interruption.
func (g *Group) begin() (done func(), err error) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	if g.IsInterrupted() {
		return nil, errStopped
	}
	g.applying++
	return func() {
		g.mutex.Lock()
		defer g.mutex.Unlock()
		g.applying--
	}, nil
}

// reserve keeps the other plans from changing machines until the returned function is
// called: a machine is changed step by step, whichever plan does it.
func (g *Group) reserve(endpoints []string) (release func()) {
	// Always in the same order, so that two plans do not wait for each other.
	slices.Sort(endpoints)
	var held []*sync.Mutex
	for _, endpoint := range slices.Compact(endpoints) {
		g.mutex.Lock()
		machine := g.machines[endpoint]
		if machine == nil {
			machine = &sync.Mutex{}
			g.machines[endpoint] = machine
		}
		g.mutex.Unlock()
		machine.Lock()
		held = append(held, machine)
	}
	return func() {
		for _, machine := range held {
			machine.Unlock()
		}
	}
}

// hold keeps the other plans of the group from changing the machines of a change. It
// fails when an interruption came while the change waited for them.
func (p *Plan) hold(change *Change) (release func(), err error) {
	if p.engine == nil {
		return func() {}, nil
	}
	var endpoints []string
	for _, one := range []place{change.at, change.before} {
		if one.machine != nil {
			endpoints = append(endpoints, one.host.Endpoint())
		}
	}
	release = p.engine.group.reserve(endpoints)
	if p.engine.group.IsInterrupted() {
		release()
		return nil, errWaited
	}
	return release, nil
}

// NewEngine returns an engine of the group, that runs no provider yet. It must be closed.
func (g *Group) NewEngine(ctx context.Context, installed Installed) *Engine {
	e := newEngine(ctx, installed)
	e.group = g
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.engines[e] = true
	return e
}
