// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostname(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := (Hostname{}).Read(root, "static"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want no name", got, err)
	}
	want := Hostname{}.Object(map[string]string{"name": "web1"})
	if err := (Hostname{}).Write(root, want); err != nil {
		t.Fatal(err)
	}
	if got, err := (Hostname{}).Read(root, "static"); err != nil || !got.Equal(want) {
		t.Errorf("got %+v (%v), want %+v", got, err, want)
	}
	check := Hostname{}.Arguments()["name"].Check
	for name, valid := range map[string]bool{"web1": true, "web1.example.com": true, "-web": false, "Web": false, "a b": false, "web-": false} {
		if got := check(name) == ""; got != valid {
			t.Errorf("%q: got valid %t, want %t", name, got, valid)
		}
	}
}
