// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// ErrWaveFailed tells that more machines of a wave failed than what is allowed.
var ErrWaveFailed = errors.New("too many machines of a wave failed")

// tooMany is the error of a wave, with its own message.
type tooMany struct{ text string }

func (e *tooMany) Error() string { return e.text }

func (e *tooMany) Is(target error) bool { return target == ErrWaveFailed }

// progress is what is known of the changes of an apply while they are made, by their
// position in the plan.
type progress struct {
	errs []error
	// stopped tells that a change was not made, or failed, and behind which one
	// before it stopped it.
	stopped []bool
	behind  []int
}

// gates keep the changes of a wave from starting until the previous waves ended well
// enough. A wave has two stages: its changes, then its health checks.
type gates struct {
	plan     *Plan
	rollout  *rollout
	progress *progress
	// open holds, for each stage, what is closed once its changes can start, or are given up.
	open []chan struct{}

	mutex sync.Mutex
	// left is the number of changes of each stage that did not end, and current the
	// stage under way.
	left    []int
	current int
	// halted tells that no other wave starts, and cause is the first change that failed
	// then, -1 when none did.
	halted bool
	cause  int
	// notes tell which machines failed.
	notes []error
	// hosts holds the names of the hosts that each wave changes. They are known before
	// the first change: the next waves may be waiting for their values.
	hosts [][]string
	// failing holds the machines that failed in the last wave that ended.
	failing map[*connection]bool
}

func newGates(p *Plan, r *rollout, made *progress) *gates {
	g := &gates{plan: p, rollout: r, progress: made, left: make([]int, 2*len(r.machines)), hosts: make([][]string, len(r.machines)), cause: -1}
	for range g.left {
		g.open = append(g.open, make(chan struct{}))
	}
	for i, change := range p.Changes {
		g.left[g.stage(i)]++
		if change.Action != None && change.object == nil && change.Host != "" {
			g.hosts[r.of[i]] = append(g.hosts[r.of[i]], change.Host)
		}
	}
	// Those that are partly chosen stay so, whatever is done of them.
	p.unfinished = p.unfinishedLeft()
	g.start(0)
	close(g.open[0])
	g.advance()
	return g
}

// stage returns the stage of a change.
func (g *gates) stage(i int) int {
	if g.plan.Changes[i].checksHealth() {
		return 2*g.rollout.of[i] + 1
	}
	return 2 * g.rollout.of[i]
}

// enter waits for the stage of a change. It tells whether the change can start, and which
// failure keeps it from it, -1 for none.
func (g *gates) enter(i int) (start bool, cause int) {
	<-g.open[g.stage(i)]
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return !g.halted, g.cause
}

// leave tells that a change ended, whether it was made or not.
func (g *gates) leave(i int) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.left[g.stage(i)]--
	g.advance()
}

// advance goes to the next stage once the current one has no change left. The caller holds
// the mutex.
func (g *gates) advance() {
	for g.current < len(g.left) && g.left[g.current] == 0 {
		if g.current%2 == 1 {
			g.judge(g.current / 2)
			g.start(g.current/2 + 1)
		}
		if g.current++; g.current < len(g.left) {
			close(g.open[g.current])
		}
	}
}

// judge decides, at the end of a wave, whether the next one starts.
func (g *gates) judge(wave int) {
	if g.halted || !g.rollout.inWaves() {
		return
	}
	g.failing = map[*connection]bool{}
	var failed []string
	elsewhere := ""
	for i, change := range g.plan.Changes {
		err := g.progress.errs[i]
		if g.rollout.of[i] != wave || err == nil && (!g.progress.stopped[i] || change.Action == None) {
			continue
		}
		if g.cause < 0 {
			g.cause = i
		}
		switch machine := change.at.machine; {
		case machine == nil && err != nil && elsewhere == "":
			elsewhere = change.Address
		case machine != nil && !g.failing[machine]:
			g.failing[machine] = true
			failed = append(failed, change.Host)
		}
	}
	lost := g.rollout.lostIn(wave)
	failed = append(failed, lost...)
	size := len(g.rollout.machines[wave]) + len(lost)
	interrupted := g.plan.engine != nil && g.plan.engine.group.IsInterrupted()
	enough := elsewhere == "" && g.rollout.limit.allows(len(failed), size)
	g.halted = interrupted || !enough
	last := wave == len(g.rollout.machines)-1
	where := fmt.Sprintf("wave %d of %d", wave+1, len(g.rollout.machines))
	switch {
	case interrupted:
	case elsewhere != "":
		g.notes = append(g.notes, &tooMany{fmt.Sprintf("%s: %s failed, and no machine counts for it%s", where, elsewhere, nextAre("not started", last))})
	case !enough:
		g.notes = append(g.notes, &tooMany{fmt.Sprintf("%s: %d of its %d machines failed, and at most %s may%s: %s", where, len(failed), size, g.rollout.limit, nextAre("not started", last), strings.Join(failed, ", "))})
	case len(failed) > 0:
		g.notes = append(g.notes, fmt.Errorf("%s: %d of its %d machines failed, as at most %s may%s: %s", where, len(failed), size, g.rollout.limit, nextAre("started", last), strings.Join(failed, ", ")))
	}
	if g.halted && len(lost) > 0 && !interrupted {
		g.notes = append(g.notes, fmt.Errorf("the last apply did not finish these machines, which cannot be reached any more: %s. Repair them, take them out with tofa state rm host.NAME, or allow them to fail with -wave and -max-failures", strings.Join(lost, ", ")))
	}
	if !g.halted {
		g.cause = -1
	}
}

// start keeps in the state that the machines of a wave are being changed, before they are,
// and that those of the wave before it that did not fail are done. An interruption, whatever
// it is, then leaves what the next apply starts with.
func (g *gates) start(wave int) {
	if g.halted || !g.rollout.inWaves() || wave >= len(g.rollout.machines) || g.plan.options.Destroy || g.plan.options.RefreshOnly || g.plan.alone {
		return
	}
	p := g.plan
	p.mutex.Lock()
	defer p.mutex.Unlock()
	hosts := maps.Clone(p.state.UnfinishedHosts)
	if hosts == nil {
		hosts = map[string]bool{}
	}
	for i, change := range p.Changes {
		if g.rollout.of[i] == wave-1 && !g.failing[change.at.machine] && !slices.Contains(p.unfinished, change.Host) {
			delete(hosts, change.Host)
		}
	}
	for _, name := range g.hosts[wave] {
		hosts[name] = true
	}
	if maps.Equal(hosts, p.state.UnfinishedHosts) {
		return
	}
	p.state.UnfinishedHosts = hosts
	if err := p.store.Write(p.state); err != nil {
		g.halted, g.cause = true, -1
		g.notes = append(g.notes, fmt.Errorf("no wave can start: %w", err))
	}
}

// finish takes out of the state the hosts that nothing is left to do for. Those that the plan
// does not look at stay.
func (p *Plan) finish(made *progress) error {
	if len(p.state.UnfinishedHosts) == 0 || p.alone || p.options.RefreshOnly {
		return nil
	}
	kept := map[string]bool{}
	for _, name := range p.unfinished {
		kept[name] = true
	}
	for _, machine := range p.away {
		for _, host := range machine.Hosts {
			kept[strings.TrimPrefix(host, "host.")] = true
		}
	}
	for i, change := range p.Changes {
		if made.errs[i] != nil || made.stopped[i] && change.Action != None {
			kept[change.Host] = true
		}
	}
	p.mutex.Lock()
	defer p.mutex.Unlock()
	before := len(p.state.UnfinishedHosts)
	maps.DeleteFunc(p.state.UnfinishedHosts, func(name string, _ bool) bool { return !kept[name] })
	if len(p.state.UnfinishedHosts) == before {
		return nil
	}
	return p.store.Write(p.state)
}

// unfinishedLeft returns the names of the hosts that the last rollout did not finish and that
// the choice leaves out, or some of them.
func (p *Plan) unfinishedLeft() []string {
	if p.options.Choice == nil || p.engine == nil {
		return nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(p.state.UnfinishedHosts)) {
		if host := p.configuration.Hosts[name]; host == nil && !p.options.Choice.named(name) || host != nil && !p.engine.picks(host) || p.options.Choice.hasTargets() && p.partly(name) {
			names = append(names, name)
		}
	}
	return names
}

func nextAre(done string, last bool) string {
	if last {
		return ""
	}
	return ", so the next waves were " + done
}

// failures returns what is to be told of the waves.
func (g *gates) failures() []error {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return slices.Clone(g.notes)
}
