// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"strings"
	"testing"
)

func (l *lab) shown(plan *Plan) string {
	l.Helper()
	var text strings.Builder
	l.check(plan.Show(&text))
	return text.String()
}

func TestOutputs(t *testing.T) {
	l := newLab(t)
	const one = "output \"a\" { value = \"one\" }\n"
	plan, diags := l.plan(one)
	if diags.HasErrors() || plan.Empty() {
		t.Fatalf("got an empty plan or %v, want an output to add", diags)
	}
	if got, want := l.shown(plan), "Outputs:\n  a: \"one\"\n\nPlan: only the outputs change.\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	l.apply(plan)
	l.want(nil, one)

	plan, _ = l.plan("output \"a\" { value = [\"two\", 3] }\n")
	if got, want := l.shown(plan), "  a: \"one\" -> [\"two\", 3]\n"; !strings.Contains(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	l.apply(plan)

	destroy, diags := Destroy(l.load(one), l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.apply(destroy)
	l.check(destroy.Close())
	if len(destroy.Outputs()) != 0 {
		t.Errorf("got the outputs %v after destroy", destroy.Outputs())
	}
}

func TestSensitiveOutputIsNotShown(t *testing.T) {
	l := newLab(t)
	const visible, hidden = "output \"a\" { value = \"hunter2\" }\n", "output \"a\" {\n  value = \"hunter2\"\n  sensitive = true\n}\n"
	// Neither when it appears nor when it stops being sensitive.
	for _, text := range []string{hidden, visible} {
		plan, _ := l.plan(text)
		if got := l.shown(plan); strings.Contains(got, "hunter2") || !strings.Contains(got, "(sensitive value)") {
			t.Errorf("got %q, want the value hidden", got)
		}
		l.apply(plan)
	}
}

func TestOutputsWaitForSuccess(t *testing.T) {
	l := newLab(t)
	plan, diags := l.plan(l.file("a", "a", "x", ""), "output \"a\" { value = file.a.path }\n")
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.overwrite("changed since the plan")
	if err := l.try(plan); err == nil || len(plan.Outputs()) != 0 {
		t.Errorf("got %v and the outputs %v, want a failure and none", err, plan.Outputs())
	}
	if _, diags := l.plan("variable \"v\" {}\noutput \"a\" { value = var.v }\n"); !strings.Contains(diags.Error(), "output.a depends on a variable") {
		t.Errorf("got %v, want an unknown value", diags)
	}
}
