// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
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
// enough.
type gates struct {
	plan     *Plan
	rollout  *rollout
	progress *progress
	// open holds, for each wave, what is closed once its changes can start, or are given up.
	open []chan struct{}

	mutex sync.Mutex
	// left is the number of changes of each wave that did not end, and current the
	// wave under way.
	left    []int
	current int
	// halted tells that no other wave starts, and cause is the first change that failed
	// then, -1 when none did.
	halted bool
	cause  int
	// notes tell which machines failed.
	notes []error
}

func newGates(p *Plan, r *rollout, made *progress) *gates {
	g := &gates{plan: p, rollout: r, progress: made, left: make([]int, len(r.machines)), cause: -1}
	for range r.machines {
		g.open = append(g.open, make(chan struct{}))
	}
	for _, wave := range r.of {
		g.left[wave]++
	}
	close(g.open[0])
	g.advance()
	return g
}

// enter waits for the wave of a change. It tells whether the change can start, and which
// failure keeps it from it, -1 for none.
func (g *gates) enter(i int) (start bool, cause int) {
	<-g.open[g.rollout.of[i]]
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return !g.halted, g.cause
}

// leave tells that a change ended, whether it was made or not.
func (g *gates) leave(i int) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.left[g.rollout.of[i]]--
	g.advance()
}

// advance goes to the next wave once the current one has no change left. The caller holds
// the mutex.
func (g *gates) advance() {
	for g.current < len(g.left)-1 && g.left[g.current] == 0 {
		g.judge(g.current)
		g.current++
		close(g.open[g.current])
	}
	if g.current == len(g.left)-1 && g.left[g.current] == 0 {
		g.judge(g.current)
	}
}

// judge decides, at the end of a wave, whether the next one starts.
func (g *gates) judge(wave int) {
	if g.halted || !g.rollout.inWaves() {
		return
	}
	machines := map[*connection]bool{}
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
		case machine != nil && !machines[machine]:
			machines[machine] = true
			failed = append(failed, change.Host)
		}
	}
	size := len(g.rollout.machines[wave])
	interrupted := g.plan.engine != nil && g.plan.engine.group.IsInterrupted()
	enough := elsewhere == "" && g.rollout.limit.allows(len(failed), size)
	g.halted = interrupted || !enough
	last := wave == len(g.left)-1
	where := fmt.Sprintf("wave %d of %d", wave+1, len(g.left))
	switch {
	case interrupted:
	case elsewhere != "":
		g.notes = append(g.notes, &tooMany{fmt.Sprintf("%s: %s failed, and no machine counts for it%s", where, elsewhere, nextAre("not started", last))})
	case !enough:
		g.notes = append(g.notes, &tooMany{fmt.Sprintf("%s: %d of its %d machines failed, and at most %s may%s: %s", where, len(failed), size, g.rollout.limit, nextAre("not started", last), strings.Join(failed, ", "))})
	case len(failed) > 0:
		g.notes = append(g.notes, fmt.Errorf("%s: %d of its %d machines failed, as at most %s may%s: %s", where, len(failed), size, g.rollout.limit, nextAre("started", last), strings.Join(failed, ", ")))
	}
	if !g.halted {
		g.cause = -1
	}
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
