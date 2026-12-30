// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key.txt")
	store := NewStore(dir, key)
	if path, err := store.Backup(&State{}); path != "" || err != nil {
		t.Errorf("got %q and %v, want nothing without a state", path, err)
	}
	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()
	saved := several()
	if err := store.Write(saved); err != nil {
		t.Fatal(err)
	}
	var path string
	// Another number gives another name to the copies of the same moment.
	saved.Serial = 100
	for range maxBackups + 2 {
		saved.Serial++
		if path, err = store.Backup(saved); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != maxBackups {
		t.Errorf("got %d copies and %v, want the last %d", len(files), err, maxBackups)
	}
	text, err := os.ReadFile(path)
	if err != nil || !isSealed(text) {
		t.Fatalf("got %v, want an encrypted copy", err)
	}
	copied, err := store.Parse(path, text)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := sameStates(saved, copied); !same || err != nil || copied.Serial != saved.Serial {
		t.Errorf("got %+v and %v, want the same state", copied, err)
	}

	store.InClear()
	if path, err = store.Backup(saved); err != nil || filepath.Ext(path) != ".json" {
		t.Errorf("got %q and %v, want a copy in clear", path, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v and %v, want a file of its owner only", info, err)
	}
}

func TestParseRefusesWhatHasNoMeaning(t *testing.T) {
	store := NewStore(t.TempDir(), "none")
	for _, text := range []string{
		"", "{", `{"format": 2}`, `{"format": 1, "resources": {"file.a": null}}`, `{"format": 1, "resources": {"file.a": {"type": "file"}}}`,
		`{"format": 1, "objects": {"a.b": null}}`, `{"format": 1, "objects": {"a.b": {"type": "a", "provider": "p"}}}`,
		`{"format": 1, "actions": {"action.command.a": null}}`, `{"format": 1, "outputs": {"a": null}}`,
	} {
		if saved, err := store.Parse("a file", []byte(text)); err == nil || !strings.HasPrefix(err.Error(), "a file") || saved != nil {
			t.Errorf("%s: got %+v and %v, want an error", text, saved, err)
		}
	}
	if saved, err := store.Parse("a file", []byte(`{"format": 1, "serial": 4}`)); err != nil || saved.Serial != 4 || saved.Resources == nil {
		t.Errorf("got %+v and %v, want an empty state", saved, err)
	}
}

func TestReplacement(t *testing.T) {
	state := func(serial int, salt string) *State { return &State{Serial: serial, Salt: []byte(salt)} }
	for _, tt := range []struct {
		current, next *State
		want          error
	}{
		{state(0, ""), state(1, "a"), nil},
		{state(2, "a"), state(2, "a"), nil},
		{state(2, "a"), state(3, ""), nil},
		{state(2, "a"), state(1, "a"), ErrOlder},
		{state(2, "a"), state(9, "b"), ErrUnrelated},
	} {
		if err := tt.current.CanBecome(tt.next); !errors.Is(err, tt.want) {
			t.Errorf("%+v by %+v: got %v, want %v", tt.current, tt.next, err, tt.want)
		}
	}
	current, next := state(5, "a"), several()
	if current.Become(next); current.Serial != 5 || len(current.Resources) != len(next.Resources) {
		t.Errorf("got %+v, want the other state with a number that does not go back", current)
	}
}
