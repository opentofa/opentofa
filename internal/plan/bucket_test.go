// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// TestNetworkLostDuringApply loses the bucket once the first change is made.
func TestNetworkLostDuringApply(t *testing.T) {
	l, server := newLab(t), statetest.New(t)
	open := func() {
		t.Helper()
		var err error
		l.store, err = state.NewBucketStore(l.configuration, filepath.Join(l.configuration, "key.txt"), server.Bucket("web"))
		l.check(err)
	}
	open()
	files := []string{l.file("a", "a", "one", ""), l.file("b", "b", "two", ""), l.file("c", "c", "three", "")}
	plan := l.want([]string{"file.a: create", "file.b: create", "file.c: create"}, files...)
	writes := 0
	server.Answers(func(r *http.Request, name string) statetest.Answer {
		if r.Method == http.MethodPut && strings.HasSuffix(name, "state.age") {
			writes++
		}
		if writes > 1 {
			return statetest.Down
		}
		return statetest.Normal
	})
	err := l.try(plan)
	var unsent *state.UnsentError
	if !errors.As(err, &unsent) || !strings.Contains(err.Error(), "changes not made because of a failure: 1") {
		t.Fatalf("got %v, want an unsent state and the last change not made", err)
	}
	l.wantFile("b", "two")
	l.wantNoFile("c")

	server.Answers(nil)
	open()
	if _, diags := l.plan(files...); !strings.Contains(diags.Error(), "tofa push") {
		t.Errorf("got %v, want to send the state first", diags)
	}
	l.check(l.store.Push())
	open()
	l.apply(l.want([]string{"file.c: create"}, files...))
	l.want(nil, files...)
}

// TestNoChangeWithoutItsLock removes the lock between the plan and the changes.
func TestNoChangeWithoutItsLock(t *testing.T) {
	l, server := newLab(t), statetest.New(t)
	var err error
	l.store, err = state.NewBucketStore(l.configuration, filepath.Join(l.configuration, "key.txt"), server.Bucket("web"))
	l.check(err)
	unlock, err := l.store.Lock()
	l.check(err)
	plan := l.want([]string{"file.a: create"}, l.file("a", "a", "one", ""))
	server.Put("web/lock", []byte("another"))
	if err := plan.Apply(func(*Change) {}); !errors.Is(err, state.ErrLockLost) {
		t.Errorf("got %v, want %v", err, state.ErrLockLost)
	}
	l.wantNoFile("a")
	if err := unlock(); !errors.Is(err, state.ErrLockLost) {
		t.Errorf("got %v, want %v", err, state.ErrLockLost)
	}
}
