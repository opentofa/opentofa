// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"testing"
)

func TestShell(t *testing.T) {
	path := filepath.Join(t.TempDir(), "it's done")
	object := Shell{}.Object(map[string]string{"create": "touch " + quote(path), "creates": path, "delete": "rm " + quote(path)})
	test := object.Attributes["unless"]
	if got, err := (Shell{}).Read("/", test); err != nil || got != nil {
		t.Fatalf("got %+v (%v), want nothing done", got, err)
	}
	if err := (Shell{}).Write("/", object); err != nil {
		t.Fatal(err)
	}
	if got, err := (Shell{}).Read("/", test); err != nil || !got.Satisfies(object) {
		t.Errorf("got %+v (%v), want it done", got, err)
	}
	if !(Shell{}).CanDelete(object.Options) || (Shell{}).CanDelete(nil) {
		t.Error("a command is undone only when it tells how")
	}
	if err := (Shell{}).DeleteWith("/", "", object.Options); err != nil {
		t.Fatal(err)
	}
	if got, err := (Shell{}).Read("/", test); err != nil || got != nil {
		t.Errorf("got %+v (%v), want it undone", got, err)
	}
	if err := (Shell{}).Write("/", Shell{}.Object(map[string]string{"create": "exit 3", "unless": "false"})); err == nil {
		t.Error("a command that fails gave no error")
	}
}
