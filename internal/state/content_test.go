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
