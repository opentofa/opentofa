// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tries")
	// Succeeds the second time.
	command := "echo >>" + path + "; [ $(wc -l <" + path + ") -ge 2 ] || { echo not yet >&2; exit 1; }"
	check := Check{}.Object(map[string]string{"command": command, "timeout": "20"})
	if err := (Check{}).Write("/", check); err != nil {
		t.Fatal(err)
	}
	if got, err := (Check{}).Read("/", command); err != nil || !got.Satisfies(check) {
		t.Errorf("got %+v (%v), want it met", got, err)
	}
	never := Check{}.Object(map[string]string{"command": "echo not yet >&2; false", "timeout": "0"})
	if err := (Check{}).Write("/", never); err == nil || !strings.Contains(err.Error(), "after 0 seconds") || !strings.Contains(err.Error(), "not yet") {
		t.Errorf("got %v, want what the command wrote", err)
	}
	if got, err := (Check{}).Read("/", "false"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want it not met", got, err)
	}
}
