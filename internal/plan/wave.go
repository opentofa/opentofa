// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"slices"
)

// Waves returns the names of the hosts to change, in groups of a size. The
// order is the one of their first change.
func (p *Plan) Waves(size int) [][]string {
	var hosts []string
	seen := map[*connection]bool{}
	for _, change := range p.Changes {
		if change.at.machine != nil && change.Action != None && !seen[change.at.machine] {
			seen[change.at.machine] = true
			hosts = append(hosts, change.Host)
		}
	}
	return slices.Collect(slices.Chunk(hosts, size))
}

// waves returns the wave of each change: it waits for the end of the previous
// ones. Every change is in the first wave when there is no size.
func (p *Plan) waves() []int {
	list := make([]int, len(p.Changes))
	if p.WaveSize <= 0 {
		return list
	}
	order := map[*connection]int{}
	for _, change := range p.Changes {
		if _, ok := order[change.at.machine]; !ok && change.at.machine != nil && change.Action != None {
			order[change.at.machine] = len(order)
		}
	}
	late := false
	for i, change := range p.Changes {
		if change.object != nil {
			// It is on no machine: it comes once what it needs is there.
			for j, other := range p.Changes[:i] {
				if change.follows(other) {
					list[i] = max(list[i], list[j])
				}
			}
			continue
		}
		// A machine without change is not in the map, and does not wait.
		list[i] = order[change.at.machine] / p.WaveSize
		if change.Previous != nil {
			list[i] = max(list[i], order[change.before.machine]/p.WaveSize)
		}
		if late = late || change.former != ""; late {
			// It is deleted after the new one, which may be in a later wave.
			for j, other := range p.Changes[:i] {
				if change.follows(other) || change.sharesMachine(other) {
					list[i] = max(list[i], list[j])
				}
			}
		}
	}
	return list
}

// order returns the changes each change waits for: those of its machine and
// its dependencies that come before it in the plan, and those of the previous
// waves. No change ever waits for itself, as none waits for a later wave.
func (p *Plan) order() ([][]int, error) {
	waves := p.waves()
	previous := make([][]int, len(p.Changes))
	for _, change := range p.Changes {
		if p.WaveSize > 0 && change.object == nil && change.at.machine == nil {
			return nil, fmt.Errorf("the host of %s is only known during the apply: it cannot be in a wave", change.Address)
		}
	}
	for i, change := range p.Changes {
		for j, other := range p.Changes {
			related := j < i && (change.sharesMachine(other) || change.follows(other))
			if related && waves[j] > waves[i] {
				return nil, fmt.Errorf("%s needs %s, whose host is in a later wave: use larger waves", change.Address, other.Address)
			}
			if related || waves[j] < waves[i] {
				previous[i] = append(previous[i], j)
			}
		}
	}
	return previous, nil
}
