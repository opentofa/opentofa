// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// apply saves a content as a command does, and returns its digest.
func (p *place) apply(bucket *state.Bucket, address, content string) string {
	p.Helper()
	store := p.open(bucket)
	unlock := lock(p.T, store)
	digest, err := save(store, read(p.T, store), address, content)
	if err := errors.Join(err, unlock()); err != nil {
		p.Fatal(err)
	}
	return digest
}

// open returns the store of a new command.
func (p *place) open(bucket *state.Bucket) *state.Store {
	p.Helper()
	store, err := state.Open(p.dir, p.key, bucket)
	if err != nil {
		p.Fatal(err)
	}
	if p.inClear {
		store.InClear()
	}
	return store
}

// want checks that the state is in a place, with its content.
func (p *place) want(bucket *state.Bucket, address, digest, content string) {
	p.Helper()
	store := p.open(bucket)
	if got := read(p.T, store); got.Resources[address] == nil {
		p.Errorf("got %+v, want %s", got, address)
	}
	if got, err := store.Content(digest); err != nil || string(got) != content {
		p.Errorf("got %q (%v), want %q", got, err, content)
	}
}

func (p *place) move(bucket *state.Bucket) error {
	p.Helper()
	_, _, err := state.Move(p.dir, p.key, bucket, p.inClear, state.Entry{}, nil)
	return err
}

func wantError(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("got %v, want %q in it", err, text)
	}
}

func (p *place) wantMisplaced(bucket *state.Bucket) {
	p.Helper()
	_, err := state.Open(p.dir, p.key, bucket)
	var misplaced *state.MisplacedError
	if !errors.As(err, &misplaced) {
		p.Errorf("got %v, want a misplaced state", err)
	}
	wantError(p.T, err, "tofa init -migrate-state")
}

func TestMoveThereAndBack(t *testing.T) {
	p := newPlace(t)
	first, second := p.server.Bucket("first"), p.server.Bucket("second")
	digest := p.apply(nil, "file.a", secret)
	p.wantMisplaced(&first)

	previous := (*state.Bucket)(nil)
	for _, bucket := range []*state.Bucket{&first, &second, nil, &first} {
		if err := p.move(bucket); err != nil {
			t.Fatal(err)
		}
		p.want(bucket, "file.a", digest, secret)
		p.wantMisplaced(previous)
		wantError(t, p.move(bucket), "is already")
		previous = bucket
	}
	for name := range p.server.Objects() {
		if strings.HasPrefix(name, "second/") && name != "second/lock" && name != "second/moved" {
			t.Errorf("%s is left in the former place", name)
		}
	}
	if _, err := os.Stat(filepath.Join(p.dir, state.Directory, "state.age")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no state here", err)
	}
	// Another computer still has the former configuration.
	former, err := state.Open(t.TempDir(), p.key, &second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = former.Read()
	wantError(t, err, "it was moved, and is now on this computer")
}

func TestMoveNeverReplacesAState(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	other := &place{T: t, server: p.server, dir: t.TempDir(), key: p.key}
	theirs := other.apply(&bucket, "file.theirs", "theirs")
	mine := p.apply(nil, "file.mine", "mine")
	if err := p.move(&bucket); !errors.Is(err, state.ErrOccupied) {
		t.Errorf("got %v, want %v", err, state.ErrOccupied)
	}
	p.want(nil, "file.mine", mine, "mine")
	other.want(&bucket, "file.theirs", theirs, "theirs")
}

func TestMoveNeedsTheLocks(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	p.apply(nil, "file.a", "a")
	other, err := state.Open(t.TempDir(), p.key, &bucket)
	if err != nil {
		t.Fatal(err)
	}
	unlock := lock(t, other)
	if err := p.move(&bucket); !errors.Is(err, state.ErrLocked) {
		t.Errorf("got %v, want %v", err, state.ErrLocked)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

// TestInterruptedMove loses the access to the bucket after each request of a move in turn:
// the state is always somewhere, and the move can be done again.
func TestInterruptedMove(t *testing.T) {
	for _, back := range []bool{false, true} {
		for limit := 1; ; limit++ {
			p := newPlace(t)
			bucket := p.server.Bucket("web")
			from, to := (*state.Bucket)(nil), &bucket
			if back {
				from, to = to, from
			}
			digest := p.apply(from, "file.a", secret)
			count := 0
			p.server.Answers(func(_ *http.Request, _ string) statetest.Answer {
				if count++; count > limit {
					return statetest.Denied
				}
				return statetest.Normal
			})
			err := p.move(to)
			p.server.Answers(nil)
			if err == nil {
				if limit < 5 {
					t.Errorf("the move took %d requests, want more", limit)
				}
				break
			}
			// Nobody holds the lock any more.
			var locked *state.LockedError
			if again := p.move(to); errors.As(again, &locked) {
				store, err := state.NewBucketStore(p.dir, p.key, bucket)
				if err := errors.Join(err, store.Unlock(locked.ID)); err != nil {
					t.Fatal(err)
				}
				again = p.move(to)
				if again != nil && !strings.Contains(again.Error(), "is already") {
					t.Fatalf("back %v, %d requests: %v", back, limit, again)
				}
			} else if again != nil && !strings.Contains(again.Error(), "is already") {
				t.Fatalf("back %v, %d requests: %v", back, limit, again)
			}
			p.want(to, "file.a", digest, secret)
		}
	}
}

func TestMoveBetweenTwoNamesOfAPlace(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	digest := p.apply(&bucket, "file.a", secret)
	renamed := bucket
	renamed.Endpoint = strings.Replace(bucket.Endpoint, "127.0.0.1", "localhost", 1)
	if err := p.move(&renamed); err != nil {
		t.Fatal(err)
	}
	p.want(&renamed, "file.a", digest, secret)
}

func TestMoveWithoutState(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web")
	store, err := state.Open(p.dir, p.key, &bucket)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock(t, store)(); err != nil {
		t.Fatal(err)
	}
	p.wantMisplaced(nil)
	if err := p.move(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Open(p.dir, p.key, nil); err != nil {
		t.Error(err)
	}
}

func TestMoveWaitsForAnUnsentState(t *testing.T) {
	p := newPlace(t)
	bucket := p.server.Bucket("web/prod")
	// The place is known since the first lock.
	store, err := state.Open(p.dir, p.key, &bucket)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock(t, store)(); err != nil {
		t.Fatal(err)
	}
	p.lose(func(*http.Request, string) statetest.Answer { return statetest.Down })
	if err := p.move(nil); !errors.Is(err, state.ErrUnsent) {
		t.Errorf("got %v, want %v", err, state.ErrUnsent)
	}
}
