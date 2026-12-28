// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newStore returns a store whose key is next to the configuration.
func newStore(dir string) *Store { return NewStore(dir, filepath.Join(dir, "key.txt")) }

func lock(t *testing.T, store *Store) func() error {
	t.Helper()
	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

func TestReadWithoutState(t *testing.T) {
	dir := t.TempDir()
	state, err := newStore(dir).Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.Resources == nil || len(state.Resources) != 0 {
		t.Errorf("got %v, want no resource", state.Resources)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("got %v (%v), want nothing created", entries, err)
	}
}

func TestWriteThenRead(t *testing.T) {
	store := newStore(t.TempDir())
	want, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	want.Resources["file.motd"] = &Resource{
		Type:       "file",
		Host:       "me",
		Connection: "local",
		Attributes: map[string]string{"path": "/etc/motd"},
		DependsOn:  []string{"file.a"},
		Versions:   []Version{{SHA256: "abc", AppliedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)}},
	}
	unlock := lock(t, store)
	for serial := 1; serial <= 2; serial++ {
		if err := store.Write(want); err != nil {
			t.Fatal(err)
		}
		got, err := store.Read()
		if err != nil {
			t.Fatal(err)
		}
		if got.Serial != serial || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v with the serial %d", got, want, serial)
		}
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(store.dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode: got %v, want 0600", info.Mode())
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	unlock := lock(t, newStore(dir))
	if _, err := newStore(dir).Lock(); !errors.Is(err, ErrLocked) {
		t.Errorf("got %v, want %v", err, ErrLocked)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := lock(t, newStore(dir))(); err != nil {
		t.Fatal(err)
	}
}

func TestReadRefusesBadState(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"not json", "{", "unexpected end"},
		{"newer format", `{"format": 2}`, "has the format 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStore(t.TempDir())
			if err := lock(t, store)(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(store.dir, clearName), []byte(tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Read(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q in it", err, tt.want)
			}
		})
	}
}
