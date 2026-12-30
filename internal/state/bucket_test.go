// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state_test

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

const secret = "hunter2"

// computer returns the store of a state in the bucket, from a computer that has
// its own directory and the key of the others.
func computer(t *testing.T, server *statetest.Server, key string) *state.Store {
	t.Helper()
	store, err := state.NewBucketStore(t.TempDir(), key, server.Bucket("web/prod"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func newKey(t *testing.T) string { return filepath.Join(t.TempDir(), "key.txt") }

func lock(t *testing.T, store *state.Store) func() error {
	t.Helper()
	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

func read(t *testing.T, store *state.Store) *state.State {
	t.Helper()
	recorded, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	return recorded
}

// save adds a resource with a content to the state, which must be locked.
func save(store *state.Store, recorded *state.State, address, content string) (digest string, err error) {
	digest, err = store.PutContent([]byte(content))
	if err != nil {
		return "", err
	}
	recorded.Resources[address] = &state.Resource{Type: "file", Host: "web1", Versions: []state.Version{{SHA256: digest}}}
	return digest, store.Write(recorded)
}

func TestBucketSharesTheState(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	first := computer(t, server, key)
	unlock := lock(t, first)
	recorded := read(t, first)
	digest, err := save(first, recorded, "file.secret", secret)
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := first.PutContent([]byte("dropped"))
	if err := errors.Join(err, first.Prune(recorded), unlock()); err != nil {
		t.Fatal(err)
	}

	second := computer(t, server, key)
	unlock = lock(t, second)
	if got := read(t, second); got.Serial != 1 || got.Resources["file.secret"] == nil {
		t.Errorf("got %+v, want the state of the first computer", got)
	}
	if content, err := second.Content(digest); err != nil || string(content) != secret {
		t.Errorf("got %q (%v), want the content", content, err)
	}
	if _, err := second.Content(dropped); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v, want the unused content to be deleted", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}

	objects := server.Objects()
	if len(objects) != 3 {
		t.Errorf("got %d objects, want the state, its lock and a content", len(objects))
	}
	for name, content := range objects {
		if !strings.HasPrefix(name, "web/prod/") || !bytes.HasPrefix(content, []byte("age-encryption.org/")) {
			t.Errorf("%s is not encrypted, or not in its place", name)
		}
		for _, text := range []string{secret, "file.secret", "web1", digest, "process"} {
			if strings.Contains(name, text) || bytes.Contains(content, []byte(text)) {
				t.Errorf("%s tells %q", name, text)
			}
		}
	}
}

func TestBucketLock(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	first, second := computer(t, server, key), computer(t, server, key)
	unlock := lock(t, first)
	recorded := read(t, first)

	_, err := second.Lock()
	var locked *state.LockedError
	if !errors.Is(err, state.ErrLocked) || !errors.As(err, &locked) {
		t.Fatalf("got %v, want a lock", err)
	}
	for _, want := range []string{"s3://states/web/prod", "@", "(process ", " since 2", "tofa force-unlock " + locked.ID} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("got %q, want %q in it", err, want)
		}
	}
	if err := second.Unlock("another"); err == nil || !strings.Contains(err.Error(), locked.ID) {
		t.Errorf("got %v, want the right ID", err)
	}

	// The first command is taken for a dead one, and is not.
	if err := second.Unlock(locked.ID); err != nil {
		t.Fatal(err)
	}
	unlockSecond := lock(t, second)
	if _, err := save(first, recorded, "file.a", "a"); !errors.Is(err, state.ErrLockLost) {
		t.Errorf("got %v, want %v", err, state.ErrLockLost)
	}
	if err := first.Prune(recorded); !errors.Is(err, state.ErrLockLost) {
		t.Errorf("got %v, want %v", err, state.ErrLockLost)
	}
	if err := unlock(); !errors.Is(err, state.ErrLockLost) {
		t.Errorf("got %v, want %v", err, state.ErrLockLost)
	}
	if got := read(t, second); got.Serial != 0 {
		t.Errorf("got %+v, want no state", got)
	}
	if err := unlockSecond(); err != nil {
		t.Errorf("got %v, want the lock of the second command to be left", err)
	}
	if err := second.Unlock(locked.ID); err == nil || !strings.Contains(err.Error(), "is not locked") {
		t.Errorf("got %v, want no lock", err)
	}
}

func TestBucketLockHasOneHolder(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	// The key and the lock exist: all of them replace the same version.
	if err := lock(t, computer(t, server, key))(); err != nil {
		t.Fatal(err)
	}
	const commands = 8
	var group sync.WaitGroup
	errs := make([]error, commands)
	for i := range commands {
		store := computer(t, server, key)
		group.Go(func() { _, errs[i] = store.Lock() })
	}
	group.Wait()
	held := 0
	for _, err := range errs {
		if err == nil {
			held++
		} else if !errors.Is(err, state.ErrLocked) {
			t.Errorf("got %v, want %v", err, state.ErrLocked)
		}
	}
	if held != 1 {
		t.Errorf("%d commands hold the lock, want 1", held)
	}
}

func TestBucketRefusesAStateThatWasNotRead(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	first := computer(t, server, key)
	unlock := lock(t, first)
	recorded := read(t, first)
	if _, err := save(first, recorded, "file.a", "a"); err != nil {
		t.Fatal(err)
	}
	// Something that does not care about the lock.
	server.Put("web/prod/state.age", []byte("another"))
	if _, err := save(first, recorded, "file.b", "b"); err == nil || !strings.Contains(err.Error(), "another command changed it") {
		t.Errorf("got %v, want a refusal", err)
	}
	if got := string(server.Objects()["web/prod/state.age"]); got != "another" {
		t.Errorf("got %q, want the other state", got)
	}
	_ = unlock()
}

func TestBucketWithoutConditions(t *testing.T) {
	for name, answer := range map[string]statetest.Answer{"ignored": statetest.Unconditional, "refused": statetest.Unsupported} {
		t.Run(name, func(t *testing.T) {
			server := statetest.New(t)
			server.Always(answer)
			if _, err := computer(t, server, newKey(t)).Lock(); err == nil || !strings.Contains(err.Error(), "does not check the conditions") {
				t.Errorf("got %v, want a refusal of the server", err)
			}
			if objects := server.Objects(); len(objects) != 0 {
				t.Errorf("got %d objects, want none", len(objects))
			}
		})
	}
}

// TestBucketOnlyChecksAbsence has a server that knows one of the conditions.
func TestBucketOnlyChecksAbsence(t *testing.T) {
	server := statetest.New(t)
	server.Answers(func(r *http.Request, _ string) statetest.Answer {
		if r.Header.Get("If-Match") != "" {
			return statetest.Unconditional
		}
		return statetest.Normal
	})
	if _, err := computer(t, server, newKey(t)).Lock(); err == nil || !strings.Contains(err.Error(), "does not check the conditions") {
		t.Errorf("got %v, want a refusal of the server", err)
	}
}

// TestBucketLostAnswer loses the answer of each write once: the next try finds
// its condition false.
func TestBucketLostAnswer(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	lost := map[string]bool{}
	server.Answers(func(r *http.Request, name string) statetest.Answer {
		if r.Method != http.MethodPut || lost[name] {
			return statetest.Normal
		}
		lost[name] = true
		return statetest.Lost
	})
	store := computer(t, server, key)
	unlock := lock(t, store)
	recorded := read(t, store)
	_, err := save(store, recorded, "file.a", "a")
	if err := errors.Join(err, unlock()); err != nil {
		t.Fatal(err)
	}
	if len(lost) != 3 {
		t.Errorf("got %v, want a lost answer for the lock, the content and the state", lost)
	}
	if got := read(t, computer(t, server, key)); got.Serial != 1 {
		t.Errorf("got the serial %d, want 1", got.Serial)
	}
}

func TestBucketKeyProblems(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	store := computer(t, server, key)
	unlock := lock(t, store)
	_, err := save(store, read(t, store), "file.a", "a")
	if err := errors.Join(err, unlock()); err != nil {
		t.Fatal(err)
	}
	without := computer(t, server, newKey(t))
	if _, err := without.Lock(); !errors.Is(err, state.ErrNoKey) || without.KeyCreated {
		t.Errorf("got %v, want a missing key and no new one", err)
	}
	if _, err := without.Read(); !errors.Is(err, state.ErrNoKey) {
		t.Errorf("got %v, want %v", err, state.ErrNoKey)
	}
}

func TestBucketIsMissing(t *testing.T) {
	server := statetest.New(t)
	place := server.Bucket("web")
	place.Bucket = "none"
	store, err := state.NewBucketStore(t.TempDir(), newKey(t), place)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(); err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Errorf("got %v, want an error and not an empty state", err)
	}
}

func TestBucketLostAtTheEnd(t *testing.T) {
	server, key := statetest.New(t), newKey(t)
	store := computer(t, server, key)
	unlock := lock(t, store)
	server.Always(statetest.Denied)
	err := unlock()
	server.Always(statetest.Normal)
	_, lockErr := computer(t, server, key).Lock()
	var locked *state.LockedError
	if !errors.As(lockErr, &locked) {
		t.Fatalf("got %v, want the lock to be left", lockErr)
	}
	if err == nil || !strings.Contains(err.Error(), "tofa force-unlock "+locked.ID) {
		t.Errorf("got %v, want how to remove the lock", err)
	}
}

// TestBucketLockFreedInTheMeantime has other commands take the lock and free it
// between the time a command reads it and the time it takes it.
func TestBucketLockFreedInTheMeantime(t *testing.T) {
	server := statetest.New(t)
	store := computer(t, server, newKey(t))
	left := 3
	server.Answers(func(r *http.Request, name string) statetest.Answer {
		if r.Method == http.MethodPut && strings.HasSuffix(name, "/lock") && left > 0 {
			left--
			return statetest.Changed
		}
		return statetest.Normal
	})
	if err := lock(t, store)(); err != nil || left != 0 {
		t.Errorf("got %v with %d refusals left, want the lock", err, left)
	}
	// It does not try for ever.
	server.Always(statetest.Changed)
	if _, err := store.Lock(); err == nil || !strings.Contains(err.Error(), "another command changed it") {
		t.Errorf("got %v, want no lock", err)
	}
}
