// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"strings"
	"testing"
)

// TestInterruptionStopsWhatWaitsForItsTurn interrupts the apply when a change
// ends: those that were not started are not made.
func TestInterruptionStopsWhatWaitsForItsTurn(t *testing.T) {
	o := newObjects(t)
	plan, diags := o.planned(New, false, "resource \"test_thing\" \"a\" {\n  count = 12\n  name  = \"a${count.index}\"\n}\n")
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	done := 0
	err := plan.Apply(func(*Change) {
		done++
		plan.engine.interrupted.Store(true)
	})
	if err == nil || !strings.Contains(err.Error(), "interrupted: changes not made: ") || done > maxParallel {
		t.Errorf("got %v after %d changes, want at most %d", err, done, maxParallel)
	}
}
