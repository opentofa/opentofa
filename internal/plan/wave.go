// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// rollout is the order in which a plan changes the machines: in waves.
type rollout struct {
	// size is the number of machines of a wave, 0 without waves, and limit tells how many
	// of them may fail.
	size  int
	limit Limit
	// of is the wave of each change. Every change is in the first one without waves.
	of []int
	// machines holds the machines that each wave changes, in the order of their first change.
	machines [][]*connection
	// names are those of the hosts of the machines.
	names map[*connection]string
	// retried is the number of waves for the machines that the last rollout did not finish,
	// which come first with what they need. The names of their hosts are in unfinished, and
	// in lost for those that cannot be reached any more: they failed.
	retried          int
	unfinished, lost []string
}

// Roll has the machines changed in waves of a size, 0 for all of them together. The next
// wave does not start once more machines than the limit failed in one. It refuses waves
// that the dependencies do not allow.
func (p *Plan) Roll(size int, limit Limit) error {
	p.WaveSize, p.MaxFailures = size, limit
	p.options.Wave, p.options.MaxFailures = size, limit
	r := p.rollOut(size)
	if !r.inWaves() {
		return nil
	}
	_, err := p.order(r)
	return err
}

// Waves returns the names of the hosts to change, in groups of a size. The
// order is the one of their first change.
func (p *Plan) Waves(size int) [][]string { return p.rollOut(size).hosts() }

// inWaves tells whether a wave waits for another one.
func (r *rollout) inWaves() bool { return r.size > 0 || r.retried > 0 }

// lostIn returns the names of the hosts that failed before a wave: it counts them.
func (r *rollout) lostIn(wave int) []string {
	if wave == r.retried-1 {
		return r.lost
	}
	return nil
}

// hosts returns the names of the hosts of each wave.
func (r *rollout) hosts() [][]string {
	var waves [][]string
	for wave, machines := range r.machines {
		var names []string
		for _, machine := range machines {
			names = append(names, r.names[machine])
		}
		names = append(names, r.lostIn(wave)...)
		if len(names) > 0 {
			waves = append(waves, names)
		}
	}
	return waves
}

// rollOut puts the changes in waves: each one waits for the end of the previous ones.
func (p *Plan) rollOut(size int) *rollout {
	r := &rollout{size: size, limit: p.MaxFailures, of: make([]int, len(p.Changes)), names: map[*connection]string{}}
	first, needed := p.unfinishedFirst(r)
	var early, line []*connection
	for _, change := range p.Changes {
		if machine := change.at.machine; machine != nil && change.Action != None && r.names[machine] == "" {
			r.names[machine] = change.Host
			if first[machine] {
				early = append(early, machine)
			} else {
				line = append(line, machine)
			}
		}
	}
	order := map[*connection]int{}
	count := 0
	inOrder := func(line []*connection) {
		for machines := range slices.Chunk(line, max(cmp.Or(size, len(line)), 1)) {
			for _, machine := range machines {
				order[machine] = count
			}
			count++
		}
	}
	inOrder(early)
	if len(r.lost) > 0 {
		count = max(count, 1)
	}
	r.retried = count
	if !r.inWaves() {
		r.machines = [][]*connection{line}
		return r
	}
	inOrder(line)
	late := false
	for i, change := range p.Changes {
		wave, listed := order[change.at.machine]
		if change.Previous != nil {
			wave = max(wave, order[change.before.machine])
		}
		if change.at.machine == nil && (needed == nil || !needed[i]) {
			// It is on no machine that is known: it waits as the other machines do.
			wave = r.retried
		}
		r.of[i] = wave
		if late = late || change.former != ""; !late && listed && !change.checksHealth() {
			continue
		}
		// It is on no machine, or on one without any change: it comes once what it needs is
		// there. A former object is deleted after the new one, which may be in a later wave,
		// and a health check comes after all the changes of its machine.
		for j, other := range p.Changes[:i] {
			if change.follows(other) || change.object == nil && change.sharesMachine(other) {
				r.of[i] = max(r.of[i], r.of[j])
			}
		}
	}
	r.machines = make([][]*connection, max(slices.Max(append(r.of, 0))+1, r.retried))
	for i, change := range p.Changes {
		if wave := r.of[i]; change.at.machine != nil && change.Action != None && !slices.Contains(r.machines[wave], change.at.machine) {
			r.machines[wave] = append(r.machines[wave], change.at.machine)
		}
	}
	return r
}

// order returns the changes each change waits for: those of its machine and
// its dependencies that come before it in the plan. No change ever waits for one of a
// later wave.
func (p *Plan) order(r *rollout) ([][]int, error) {
	previous := make([][]int, len(p.Changes))
	for _, change := range p.Changes {
		if r.size > 0 && change.object == nil && change.at.machine == nil {
			return nil, fmt.Errorf("the host of %s is only known during the apply: it cannot be in a wave", change.Address)
		}
	}
	for i, change := range p.Changes {
		for j, other := range p.Changes[:i] {
			if !change.sharesMachine(other) && !change.follows(other) {
				continue
			}
			if r.of[j] > r.of[i] {
				return nil, fmt.Errorf("%s needs %s, whose host is in a later wave: use larger waves", change.Address, other.Address)
			}
			previous[i] = append(previous[i], j)
		}
	}
	return previous, nil
}

// unfinishedFirst finds the machines that the last rollout did not finish, and returns them
// with those that they need, and the changes that come with them.
func (p *Plan) unfinishedFirst(r *rollout) (machines map[*connection]bool, needed []bool) {
	if len(p.state.UnfinishedHosts) == 0 || p.alone || p.options.RefreshOnly || p.options.Destroy {
		return nil, nil
	}
	for _, machine := range p.away {
		for _, host := range machine.Hosts {
			if name := strings.TrimPrefix(host, "host."); p.state.UnfinishedHosts[name] {
				r.lost = append(r.lost, name)
			}
		}
	}
	machines = map[*connection]bool{}
	for _, change := range p.Changes {
		if change.Action != None && change.at.machine != nil && p.state.UnfinishedHosts[change.Host] {
			machines[change.at.machine] = true
			if !slices.Contains(r.unfinished, change.Host) {
				r.unfinished = append(r.unfinished, change.Host)
			}
		}
	}
	needed = make([]bool, len(p.Changes))
	for again := len(machines) > 0; again; {
		again = false
		for i, change := range slices.Backward(p.Changes) {
			if needed[i] || !machines[change.at.machine] && !machines[change.before.machine] && !p.isNeeded(i, needed) {
				continue
			}
			needed[i], again = true, true
			for _, machine := range []*connection{change.at.machine, change.before.machine} {
				if machine != nil {
					machines[machine] = true
				}
			}
		}
	}
	return machines, needed
}

// isNeeded tells whether a change comes before one of those that are needed, which depends
// on it.
func (p *Plan) isNeeded(i int, needed []bool) bool {
	for j := i + 1; j < len(p.Changes); j++ {
		if needed[j] && p.Changes[j].follows(p.Changes[i]) {
			return true
		}
	}
	return false
}

// showWaves tells in which order the machines are changed, and what stops it.
func (p *Plan) showWaves(text *strings.Builder) {
	r := p.rollOut(p.WaveSize)
	if p.Empty() {
		return
	}
	if left := p.unfinishedLeft(); len(left) > 0 {
		how := "left out"
		if p.options.Choice.hasTargets() {
			how = "left out, or some of it"
		}
		fmt.Fprintf(text, "Not finished by the last apply in waves, and %s: %s.\n\n", how, strings.Join(left, ", "))
	}
	if !r.inWaves() {
		return
	}
	var waves []string
	for _, hosts := range r.hosts() {
		waves = append(waves, strings.Join(hosts, ", "))
	}
	if len(waves) == 0 {
		return
	}
	fmt.Fprintf(text, "Waves: %s.\n  the next ones are not started %s\n", strings.Join(waves, " | "), r.limit.text())
	if len(r.unfinished) > 0 {
		fmt.Fprintf(text, "  first, as the last apply did not finish them: %s\n", strings.Join(r.unfinished, ", "))
	}
	if len(r.lost) > 0 {
		fmt.Fprintf(text, "  failed, as the last apply did not finish them and they cannot be reached: %s\n", strings.Join(r.lost, ", "))
		if len(r.machines[r.retried-1]) == 0 && !r.limit.allows(len(r.lost), len(r.lost)) {
			text.WriteString("  so nothing is changed on the other machines\n")
		}
	}
	if checks := p.healthChecks(); len(checks) > 0 {
		fmt.Fprintf(text, "  health checks before the next ones: %d (%s)\n", len(checks), strings.Join(blocksOf(checks), ", "))
	}
	text.WriteString("\n")
}

// wavesDescription is the order of the changes for other programs.
type wavesDescription struct {
	// Hosts holds the names of the hosts of each wave.
	Hosts [][]string `json:"hosts"`
	// MaxFailures is the number of machines of a wave that may fail, or their share.
	MaxFailures string `json:"max_failures"`
	// HealthChecks holds the addresses of what must succeed before the next wave.
	HealthChecks []string `json:"health_checks,omitempty"`
	// Unfinished holds the hosts that come first, as the last apply did not finish them, and
	// Lost those of them that cannot be reached, which failed.
	Unfinished []string `json:"unfinished,omitempty"`
	Lost       []string `json:"lost,omitempty"`
}

func (p *Plan) describeWaves() *wavesDescription {
	r := p.rollOut(p.WaveSize)
	if !r.inWaves() {
		return nil
	}
	return &wavesDescription{Hosts: append([][]string{}, r.hosts()...), MaxFailures: r.limit.String(), HealthChecks: p.healthChecks(), Unfinished: r.unfinished, Lost: r.lost}
}
