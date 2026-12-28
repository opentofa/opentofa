// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestWaves(t *testing.T) {
	names := []string{"a", "b", "c", "d"}
	l := newLab(t)
	var resources []string
	for _, name := range names {
		l.remote(name)
		resources = append(resources, on(name, ""))
	}
	plan, diags := l.plan(resources...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := fmt.Sprint(plan.Waves(3)); got != "[[a b c] [d]]" {
		t.Errorf("got the waves %s", got)
	}
	plan.WaveSize = 2
	var done []string
	l.check(os.Remove(l.remotes["c"]))
	err := plan.Apply(func(change *Change) { done = append(done, change.Host) })
	if err == nil || !strings.Contains(err.Error(), "file.c: ") {
		t.Fatalf("got %v, want the failure of c", err)
	}
	// The first wave ends before the second one starts.
	slices.Sort(done[:2])
	if !slices.Equal(done[:2], []string{"a", "b"}) {
		t.Errorf("got %v, want a and b first", done)
	}
}

func TestFailureStopsTheNextWaves(t *testing.T) {
	l := newLab(t)
	l.remote("a")
	onB := l.remote("b")
	plan, diags := l.plan(on("a", ""), on("b", ""))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	plan.WaveSize = 1
	l.check(os.Remove(l.remotes["a"]))
	if err := plan.Apply(func(*Change) {}); err == nil || !strings.Contains(err.Error(), "because of a failure: 1") {
		t.Errorf("got %v", err)
	}
	l.wantExists(onB, false)
}

func TestImpossibleWaves(t *testing.T) {
	l := newLab(t)
	onA := l.remote("a")
	l.remote("b")
	last := "resource \"file\" \"last\" {\n  host = host.a\n  path = \"/last\"\n  content = \"\"\n  depends_on = [file.b]\n}\n"
	plan, diags := l.plan(on("a", ""), on("b", ""), last)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	plan.WaveSize = 1
	if err := plan.Apply(func(*Change) {}); err == nil || !strings.Contains(err.Error(), "file.last needs file.b") {
		t.Errorf("got %v, want the waves to be refused", err)
	}
	l.wantExists(onA, false)
}
