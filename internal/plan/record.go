// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"sync"
	"sync/atomic"
)

// recorder writes the state once for the changes that end together: the whole state is
// written each time, which takes longer than most changes when there are many resources.
type recorder struct {
	// arriving is the number of changes that wait for the mutex of the plan to record
	// what they did.
	arriving atomic.Int64
	// next is the write that the changes recorded since the last one wait for, and written
	// tells that one was made. The mutex of the plan protects them.
	next    *write
	written *sync.Cond
}

type write struct {
	// needed tells that something changed in the state.
	needed, done bool
	err          error
}

// record has a function change the state and tell whether it did, then returns once the
// state is written with it. The last one of those that came together writes it.
func (p *Plan) record(change func() (changed bool, err error)) error {
	r := &p.recorder
	r.arriving.Add(1)
	p.mutex.Lock()
	defer p.mutex.Unlock()
	r.arriving.Add(-1)
	if r.written == nil {
		r.written, r.next = sync.NewCond(&p.mutex), &write{}
	}
	mine := r.next
	changed, err := change()
	mine.needed = mine.needed || changed
	if r.arriving.Load() > 0 {
		// The next one writes it, or the one after.
		for changed && !mine.done {
			r.written.Wait()
		}
	} else {
		if mine.needed {
			mine.err = p.store.Write(p.state)
		}
		mine.done, r.next = true, &write{}
		r.written.Broadcast()
	}
	if err != nil || !changed {
		return err
	}
	return mine.err
}
