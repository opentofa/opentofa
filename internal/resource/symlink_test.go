// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"testing"
)

func TestSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "current")
	for _, target := range []string{"v1", "/opt/v2"} {
		want := declared(map[string]string{"path": path, "target": target})
		if err := (Symlink{}).Write("/", want); err != nil {
			t.Fatal(err)
		}
		if got, err := (Symlink{}).Read("/", path); err != nil || !got.Equal(want) {
			t.Errorf("got %+v (%v), want %+v", got, err, want)
		}
	}
	if err := (Symlink{}).Delete("/", path); err != nil {
		t.Fatal(err)
	}
	if got, err := (Symlink{}).Read("/", path); err != nil || got != nil {
		t.Errorf("got %v (%v), want no link", got, err)
	}
	if _, err := (Symlink{}).Read("/", dir); err == nil {
		t.Error("a directory was taken for a link")
	}
}
