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

// place is a configuration on a computer.
type place struct {
	*testing.T
	server   *statetest.Server
	dir, key string
	// inClear is the form that the configuration wants.
	inClear bool
}

func newPlace(t *testing.T) *place {
	t.Helper()
	return &place{T: t, server: statetest.New(t), dir: t.TempDir(), key: newKey(t)}
}

// command returns the store of a new command.
func (p *place) command() *state.Store {
	p.Helper()
	store, err := state.NewBucketStore(p.dir, p.key, p.server.Bucket("web/prod"))
	if err != nil {
		p.Fatal(err)
	}
	if p.inClear {
		store.InClear()
	}
	return store
}

func (p *place) unsent() string { return filepath.Join(p.dir, state.Directory, "unsent") }

// lose has a command that saves a first change, then loses the network after a
// second one, as told by the answers to the writes.
func (p *place) lose(answer func(r *http.Request, name string) statetest.Answer) (digest string) {
	p.Helper()
	store := p.command()
	unlock := lock(p.T, store)
	recorded := read(p.T, store)
	if _, err := save(store, recorded, "file.a", "a"); err != nil {
		p.Fatal(err)
	}
	if err := store.Ready(); err != nil {
		p.Fatal(err)
	}
	p.server.Answers(answer)
	digest, err := save(store, recorded, "file.b", secret)
	var unsent *state.UnsentError
	if !errors.As(err, &unsent) || !strings.Contains(err.Error(), "tofa push") {
		p.Fatalf("got %v, want an unsent state and how to send it", err)
	}
	if err := store.Ready(); err == nil {
		p.Error("the command goes on without saving")
	}
	if content, err := store.Content(digest); err != nil || string(content) != secret {
		p.Errorf("got %q (%v), want the content that waits", content, err)
	}
	if err := unlock(); err != nil {
		p.Errorf("got %v, want the lock to be left", err)
	}
	p.server.Answers(nil)
	return digest
}

// refused checks that a store finds the unsent state.
func (p *place) refused(store *state.Store) {
	p.Helper()
	_, readErr := store.Read()
	_, lockErr := store.Lock()
	for _, err := range []error{readErr, lockErr} {
		if !errors.Is(err, state.ErrUnsent) || !strings.Contains(err.Error(), "tofa push") {
			p.Errorf("got %v, want %v", err, state.ErrUnsent)
		}
	}
}

func TestPushAfterALostNetwork(t *testing.T) {
	down := func(*http.Request, string) statetest.Answer { return statetest.Down }
	// The state arrives, and its answer does not.
	lost := func(r *http.Request, name string) statetest.Answer {
		if r.Method == http.MethodPut && strings.HasSuffix(name, "state.age") {
			return statetest.Lost
		}
		if r.Method == http.MethodPut {
			return statetest.Down
		}
		return statetest.Normal
	}
	for name, answer := range map[string]func(*http.Request, string) statetest.Answer{"down": down, "lost contents": lost} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			digest := p.lose(answer)
			p.refused(p.command())
			if _, err := computer(t, p.server, p.key).Lock(); !errors.Is(err, state.ErrLocked) {
				t.Errorf("got %v, want the state to stay locked", err)
			}
			for _, name := range []string{"state.age", "info.json"} {
				if text, err := os.ReadFile(filepath.Join(p.unsent(), name)); err != nil || strings.Contains(string(text), secret) {
					t.Errorf("%s: got %q (%v), want nothing in clear", name, text, err)
				}
			}

			if err := p.command().Push(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(p.unsent()); !os.IsNotExist(err) {
				t.Errorf("got %v, want nothing left here", err)
			}
			other := computer(t, p.server, p.key)
			unlock := lock(t, other)
			if got := read(t, other); got.Resources["file.a"] == nil || got.Resources["file.b"] == nil {
				t.Errorf("got %+v, want both changes", got)
			}
			if content, err := other.Content(digest); err != nil || string(content) != secret {
				t.Errorf("got %q (%v), want the content", content, err)
			}
			if err := unlock(); err != nil {
				t.Error(err)
			}
			if err := p.command().Push(); err == nil || !strings.Contains(err.Error(), "nothing to send") {
				t.Errorf("got %v, want nothing to send", err)
			}
		})
	}
}

func TestPushRefusesToReplaceAnotherState(t *testing.T) {
	p := newPlace(t)
	p.lose(func(*http.Request, string) statetest.Answer { return statetest.Down })
	other := computer(t, p.server, p.key)
	_, err := other.Lock()
	var locked *state.LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("got %v, want a lock", err)
	}
	if err := other.Unlock(locked.ID); err != nil {
		t.Fatal(err)
	}
	unlock := lock(t, other)
	if err := p.command().Push(); !errors.Is(err, state.ErrLocked) {
		t.Errorf("got %v, want %v", err, state.ErrLocked)
	}
	_, err = save(other, read(t, other), "file.c", "c")
	if err := errors.Join(err, unlock()); err != nil {
		t.Fatal(err)
	}
	if err := p.command().Push(); err == nil || !strings.Contains(err.Error(), "another command changed it since") {
		t.Errorf("got %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(p.unsent(), "state.age")); err != nil {
		t.Errorf("got %v, want the unsent state to be kept", err)
	}
	unlock = lock(t, other)
	if got := read(t, other); got.Resources["file.c"] == nil || got.Resources["file.b"] != nil {
		t.Errorf("got %+v, want the state of the other command", got)
	}
	if err := unlock(); err != nil {
		t.Error(err)
	}
}

// TestLostAnswerThenAnotherWrite has the former state of the same command in the
// bucket, without the command knowing it.
func TestLostAnswerThenAnotherWrite(t *testing.T) {
	p := newPlace(t)
	store := p.command()
	unlock := lock(t, store)
	recorded := read(t, store)
	arrived := false
	p.server.Answers(func(r *http.Request, name string) statetest.Answer {
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(name, "state.age"):
			arrived = true
			return statetest.Lost
		case arrived:
			return statetest.Down
		}
		return statetest.Normal
	})
	if _, err := save(store, recorded, "file.a", "a"); err == nil {
		t.Fatal("the state is sent, want a lost network")
	}
	p.server.Answers(nil)
	if _, err := save(store, recorded, "file.b", "b"); err != nil {
		t.Errorf("got %v, want the state to be sent", err)
	}
	if err := errors.Join(store.Ready(), unlock()); err != nil {
		t.Error(err)
	}
	if got := read(t, p.command()); len(got.Resources) != 2 {
		t.Errorf("got %+v, want both changes", got)
	}
}
