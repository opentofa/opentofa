// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"
)

func TestContent(t *testing.T) {
	store := newStore(t.TempDir())
	for _, want := range []string{"", "hello\n", strings.Repeat("a line\n", 1000), "\x00\xff"} {
		digest, err := store.PutContent([]byte(want))
		if err != nil {
			t.Fatal(err)
		}
		again, err := store.PutContent([]byte(want))
		if err != nil || again != digest {
			t.Errorf("got %s (%v), want the same digest %s", again, err, digest)
		}
		got, err := store.Content(digest)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if _, err := store.Content("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v, want %v", err, fs.ErrNotExist)
	}
}

func TestContentReportsDamage(t *testing.T) {
	store := newStore(t.TempDir())
	a, errA := store.PutContent([]byte("a"))
	b, errB := store.PutContent([]byte("b"))
	nameA, _, errNameA := store.contentNames(a)
	nameB, _, errNameB := store.contentNames(b)
	if err := errors.Join(errA, errB, errNameA, errNameB, os.Rename(store.files.path(nameA), store.files.path(nameB))); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Content(b); err == nil || !strings.Contains(err.Error(), "is damaged") {
		t.Errorf("got %v, want a damaged content", err)
	}
}

func TestRecordKeepsLastVersions(t *testing.T) {
	resource := &Resource{}
	for i := range MaxVersions + 5 {
		for range 2 {
			resource.Record(fmt.Sprint(i), time.Now())
		}
	}
	if len(resource.Versions) != MaxVersions {
		t.Fatalf("got %d versions, want %d", len(resource.Versions), MaxVersions)
	}
	if first, last := resource.Versions[0].SHA256, resource.Versions[MaxVersions-1].SHA256; first != "14" || last != "5" {
		t.Errorf("got versions from %s to %s, want from 14 to 5", first, last)
	}
}

func TestPrune(t *testing.T) {
	store := newStore(t.TempDir())
	if err := store.Prune(&State{}); err != nil {
		t.Fatal(err)
	}
	kept, errKept := store.PutContent([]byte("kept"))
	dropped, errDropped := store.PutContent([]byte("dropped"))
	if err := errors.Join(errKept, errDropped); err != nil {
		t.Fatal(err)
	}
	state := &State{Resources: map[string]*Resource{"file.a": {Versions: []Version{{SHA256: kept}}}}}
	if err := store.Prune(state); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Content(kept); err != nil {
		t.Error(err)
	}
	if _, err := store.Content(dropped); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v, want %v", err, fs.ErrNotExist)
	}
}

// interrupted are files that stop to change after some changes.
type interrupted struct {
	files
	left int
}

var errInterrupted = errors.New("interrupted")

func (i *interrupted) write(name string, content []byte) error {
	if i.left--; i.left < 0 {
		return errInterrupted
	}
	return i.files.write(name, content)
}

func (i *interrupted) remove(name string) error {
	if i.left--; i.left < 0 {
		return errInterrupted
	}
	return i.files.remove(name)
}

// TestInterruptedLocalConversion stops a conversion after each of its changes in
// turn: the state and its content can be read in both forms.
func TestInterruptedLocalConversion(t *testing.T) {
	for _, inClear := range []bool{true, false} {
		for limit := 0; ; limit++ {
			dir := t.TempDir()
			opened := func(inClear bool) *Store {
				store := newStore(dir)
				store.inClear = inClear
				return store
			}
			digest := save(t, opened(!inClear))
			store := opened(inClear)
			state, err := store.Read()
			if err != nil {
				t.Fatal(err)
			}
			store.files = &interrupted{files: store.files, left: limit}
			delete(state.Resources, "file.secret")
			state.Resources["file.new"] = &Resource{Type: "file"}
			err = store.Write(state)
			if err == nil {
				if limit < 5 {
					t.Errorf("the conversion made %d changes, want more", limit)
				}
				break
			}
			if !errors.Is(err, errInterrupted) {
				t.Fatal(err)
			}
			for _, form := range []bool{!inClear, inClear} {
				again := opened(form)
				found, err := again.Read()
				if err != nil || found.Resources["file.secret"] == nil {
					t.Errorf("in clear %v, %d changes: got %+v (%v), want the former state", form, limit, found, err)
				}
				if content, err := again.Content(digest); err != nil || string(content) != "hunter2" {
					t.Errorf("in clear %v, %d changes: got %q (%v), want the content", form, limit, content, err)
				}
			}
		}
	}
}

// TestSaltIsNew encrypts a state in clear whose salt anyone could have read.
func TestSaltIsNew(t *testing.T) {
	store := newStore(t.TempDir())
	if err := errors.Join(lock(t, store)(), os.WriteFile(store.files.path(clearName), []byte(`{"format": 1, "salt": "AAAA"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(); err != nil {
		t.Fatal(err)
	}
	if err := store.Convert(); err != nil {
		t.Fatal(err)
	}
	if state, err := store.Read(); err != nil || len(state.Salt) != 32 {
		t.Errorf("got %+v (%v), want a new salt", state, err)
	}
}
