// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectoryMode(t *testing.T) {
	check := Directory{}.Arguments()["mode"].Check
	for mode, valid := range map[string]bool{"0755": true, "2750": true, "1777": true, "4755": false, "755": false} {
		if got := check(mode) == ""; got != valid {
			t.Errorf("%s: got valid %t, want %t", mode, got, valid)
		}
	}
}

func TestDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	if got, err := (Directory{}).Read("/", path); err != nil || got != nil {
		t.Fatalf("got %v (%v), want no directory", got, err)
	}
	for _, mode := range []string{"", "0700", "2750"} {
		arguments := map[string]string{"path": path}
		if mode != "" {
			arguments["mode"] = mode
		}
		want := Directory{}.Object(arguments)
		if err := (Directory{}).Write("/", want); err != nil {
			t.Fatal(err)
		}
		if got, err := (Directory{}).Read("/", path); err != nil || !got.Satisfies(want) {
			t.Errorf("got %+v (%v), want %+v", got, err, want)
		}
	}
	file := filepath.Join(path, "file")
	write(t, file, "")
	if err := (Directory{}).Delete("/", path); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("got %v, want the directory to stay", err)
	}
	if _, err := (Directory{}).Read("/", file); err == nil {
		t.Error("a file was taken for a directory")
	}
	if err := (File{}).Delete("/", file); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := (Directory{}).Delete("/", path); err != nil {
			t.Error(err)
		}
	}
}
