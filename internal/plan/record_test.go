// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/state"
)

// together has changes come to record what they did while another one holds the state.
func (l *lab) together(p *Plan, changes ...func() (bool, error)) []error {
	l.Helper()
	errs := make([]error, len(changes))
	var group sync.WaitGroup
	p.mutex.Lock()
	for i, change := range changes {
		group.Go(func() { errs[i] = p.record(change) })
	}
	for deadline := time.Now().Add(10 * time.Second); p.recorder.arriving.Load() < int64(len(changes)); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			l.Fatal("the changes do not come")
		}
	}
	p.mutex.Unlock()
	ended := make(chan struct{})
	go func() {
		group.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		l.Fatal("a change waits for a write that nobody makes")
	}
	return errs
}

func TestRecordTogether(t *testing.T) {
	l := newLab(t)
	empty, err := l.store.Read()
	l.check(err)
	p := &Plan{store: l.store, state: empty}
	refused := errors.New("refused")
	add := func(i int) func() (bool, error) {
		return func() (bool, error) {
			p.state.Resources[fmt.Sprintf("file.f%d", i)] = &state.Resource{Type: "file"}
			return true, nil
		}
	}
	// Whichever comes last, all is written, and once.
	for round := range 20 {
		before := p.state.Serial
		errs := l.together(p, add(4*round), func() (bool, error) { return false, nil }, add(4*round+1), func() (bool, error) { return false, refused }, add(4*round+2))
		for i, err := range errs {
			if want := map[int]error{3: refused}[i]; !errors.Is(err, want) {
				t.Errorf("change %d: got %v, want %v", i, err, want)
			}
		}
		if writes := p.state.Serial - before; writes != 1 {
			t.Errorf("got %d writes for changes that come together, want one", writes)
		}
		saved, err := l.store.Read()
		l.check(err)
		if len(saved.Resources) != 3*(round+1) {
			t.Fatalf("got %d resources in the state, want %d", len(saved.Resources), 3*(round+1))
		}
	}
	// Nothing is written for nothing.
	before := p.state.Serial
	l.check(p.record(func() (bool, error) { return false, nil }))
	if p.state.Serial != before {
		t.Error("the state was written without any change")
	}
}

// TestRecordFailure cannot write the state: every change that waits for it knows.
func TestRecordFailure(t *testing.T) {
	l := newLab(t)
	empty, err := l.store.Read()
	l.check(err)
	p := &Plan{store: l.store, state: empty}
	l.check(os.WriteFile(filepath.Join(l.configuration, state.Directory), nil, 0o600))
	changed := func() (bool, error) { return true, nil }
	for i, err := range l.together(p, changed, changed, func() (bool, error) { return false, nil }, changed) {
		if (err != nil) != (i != 2) {
			t.Errorf("change %d: got %v", i, err)
		}
	}
	// The next one tries again.
	l.check(os.Remove(filepath.Join(l.configuration, state.Directory)))
	l.check(p.record(changed))
}
