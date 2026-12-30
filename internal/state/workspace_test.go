// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

func TestWorkspaceNames(t *testing.T) {
	for name, want := range map[string]bool{"default": true, "eu-1.b_c": true, "": false, ".": false, "..": false, ".a": false, "-a": false, "a/b": false, "a b": false, "a\n": false, strings.Repeat("a", 91): false} {
		if got := state.IsWorkspace(name); got != want {
			t.Errorf("%q: got %t, want %t", name, got, want)
		}
	}
	for _, dir := range []string{".", "live", "/srv/live", "../live"} {
		if configuration, name := state.WorkspaceAt(state.WorkspaceHome(dir, "eu")); configuration != dir || name != "eu" {
			t.Errorf("%s: got %s and %s", dir, configuration, name)
		}
		if configuration, name := state.WorkspaceAt(state.WorkspaceHome(dir, state.DefaultWorkspace)); configuration != dir || name != state.DefaultWorkspace {
			t.Errorf("%s: got %s and %s", dir, configuration, name)
		}
	}
	if _, name := state.WorkspaceAt("live/.tofa/units/web"); name != state.DefaultWorkspace {
		t.Errorf("got %s for a unit", name)
	}
}

func TestWorkspaces(t *testing.T) {
	server := statetest.New(t)
	bucket := server.Bucket("web")
	for _, place := range []*state.Bucket{nil, &bucket} {
		dir, key := t.TempDir(), filepath.Join(t.TempDir(), "key.txt")
		write := func(name string) *state.Store {
			t.Helper()
			store, err := state.Open(state.WorkspaceHome(dir, name), key, place.Workspace(name))
			if err != nil {
				t.Fatal(err)
			}
			unlock, err := store.Lock()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = unlock() }()
			digest, err := store.PutContent([]byte("content of " + name))
			if err != nil {
				t.Fatal(err)
			}
			recorded, err := store.Read()
			if err != nil {
				t.Fatal(err)
			}
			recorded.Resources["file."+name] = &state.Resource{Type: "file", Versions: []state.Version{{SHA256: digest}}}
			if err := store.Write(recorded); err != nil {
				t.Fatal(err)
			}
			return store
		}
		first := write(state.DefaultWorkspace)
		write("eu")
		last := write("us")
		names, err := state.Workspaces(dir, key, place)
		if err != nil || !slices.Equal(names, []string{"default", "eu", "us"}) {
			t.Errorf("got %v and %v", names, err)
		}
		if place != nil {
			// Another computer only knows the bucket.
			names, err := state.Workspaces(t.TempDir(), key, place)
			if err != nil || !slices.Equal(names, []string{"default", "eu", "us"}) {
				t.Errorf("got %v and %v", names, err)
			}
		}

		unlock, err := last.Lock()
		if err != nil {
			t.Fatal(err)
		}
		if err := last.Drop(); err != nil {
			t.Fatal(err)
		}
		if err := unlock(); err != nil {
			t.Error(err)
		}
		if err := os.RemoveAll(last.Home()); err != nil {
			t.Fatal(err)
		}
		if names, err = state.Workspaces(dir, key, place); err != nil || !slices.Equal(names, []string{"default", "eu"}) {
			t.Errorf("got %v and %v after one was deleted", names, err)
		}
		if recorded, err := first.Read(); err != nil || recorded.Resources["file.default"] == nil || len(recorded.Resources) != 1 {
			t.Errorf("got %v and %v, want the default state as it was", recorded, err)
		}
	}
}
