// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// logs declares an action that adds a line to a file.
func (l *lab) logs() string {
	return "action \"command\" \"log\" {\n  host = host.me\n  command = \"echo ran >>" + l.path("log") + "\"\n  triggered_by = [file.a, file.b]\n}\n"
}

func (l *lab) wantRuns(want int) {
	l.Helper()
	text, err := os.ReadFile(l.path("log"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.Fatal(err)
	}
	if got := strings.Count(string(text), "ran\n"); got != want {
		l.Errorf("the action ran %d times, want %d", got, want)
	}
}

func TestActionRunsOnceAfterItsTriggers(t *testing.T) {
	l := newLab(t)
	both := func(a string) []string {
		return []string{l.file("a", "a", a, ""), l.file("b", "b", "b\n", ""), l.logs()}
	}
	plan := l.want([]string{"file.a: create", "file.b: create", "action.command.log: run"}, both("1\n")...)
	l.wantShown(plan, "after the change of file.a, file.b", "Plan: 2 to create, 1 to run.")
	l.apply(plan)
	l.wantRuns(1)
	l.want(nil, both("1\n")...)
	l.apply(l.want([]string{"file.a: update", "action.command.log: run"}, both("2\n")...))
	l.wantRuns(2)
}

func TestFailedActionIsDoneLater(t *testing.T) {
	l := newLab(t)
	failing := "action \"command\" \"log\" {\n  host = host.me\n  command = \"exit 1\"\n  triggered_by = [file.a]\n}\n"
	resources := []string{l.file("a", "a", "a\n", ""), l.file("b", "b", "b\n", "")}
	plan := l.want([]string{"file.a: create", "file.b: create", "action.command.log: run"}, append(resources, failing)...)
	if err := plan.Apply(func(*Change) {}); err == nil || !strings.Contains(err.Error(), "action.command.log: ") {
		t.Fatalf("got %v, want the failure of the action", err)
	}
	plan = l.want([]string{"action.command.log: run"}, append(resources, l.logs())...)
	l.wantShown(plan, "still to do since the last apply")
	l.apply(plan)
	l.wantRuns(1)
	l.want(nil, append(resources, l.logs())...)
}

func TestLongCommandIsShownAsABlock(t *testing.T) {
	l := newLab(t)
	plan := l.want([]string{"file.a: create", "action.command.long: run"}, l.file("a", "a", "a\n", ""),
		"action \"command\" \"long\" {\n  host = host.me\n  command = \"echo a\\n\\techo b\"\n  triggered_by = [file.a]\n}\n")
	l.wantShown(plan, "  command:\n    echo a\n    \techo b\n")
}

func TestActionErrors(t *testing.T) {
	l := newLab(t)
	_, diags := l.plan("action \"reboot\" \"a\" { host = host.me }\n")
	wantDetail(t, diags, "no action type \"reboot\"")
	_, diags = l.plan("action \"command\" \"a\" { host = host.me }\n")
	wantDetail(t, diags, "\"command\" is required")
}

func TestRunAction(t *testing.T) {
	l := newLab(t)
	configuration := l.load(l.file("a", "a", "a\n", ""), l.file("b", "b", "b\n", ""), l.logs())
	plan, diags := RunAction("action.command.log")(configuration, l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	defer func() { l.check(plan.Close()) }()
	l.wantShown(plan, "Plan: 1 to run.")
	l.apply(plan)
	l.wantRuns(1)
	l.wantNoFile("a")
	_, diags = RunAction("action.command.other")(configuration, l.store, l.connect)
	wantDetail(t, diags, "is not declared")
}

func TestCheckAfterAnAction(t *testing.T) {
	l := newLab(t)
	// The check comes after what the action writes, and the file c after it.
	resources := func(a string) []string {
		return []string{
			l.file("a", "a", a, ""), l.file("b", "b", "b\n", ""), l.logs(),
			"resource \"check\" \"log\" {\n  host = host.me\n  command = \"test -s " + l.path("log") + "\"\n  timeout = 0\n  depends_on = [action.command.log]\n}\n",
			l.file("c", "c", "c\n", "depends_on = [check.log]"),
		}
	}
	l.apply(l.want([]string{"file.a: create", "file.b: create", "action.command.log: run", "check.log: create", "file.c: create"}, resources("1\n")...))
	l.wantRuns(1)
	l.want(nil, resources("1\n")...)

	// The check succeeds when the plan is made, and no longer does after the action.
	broken := resources("2\n")
	broken[2] = strings.Replace(broken[2], "echo ran >>", "echo ran; : >", 1)
	broken[4] = l.file("c", "c", "d\n", "depends_on = [check.log]")
	plan := l.want([]string{"file.a: update", "action.command.log: run", "file.c: update"}, broken...)
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "check.log: still not met") {
		t.Errorf("got %v, want the check to fail", err)
	}
	l.wantFile("c", "c\n")

	// What was removed does not wait for an action that is no longer there.
	l.apply(l.want([]string{"file.c: delete", "check.log: forget", "file.b: delete", "file.a: delete"}))
}

// logsRemovals declares an action that adds a line to a file, also once one of
// its triggers is removed. The file kept must be there.
func (l *lab) logsRemovals(triggers string) string {
	return "action \"command\" \"log\" {\n  host = host.me\n  command = \"cat " + l.path("kept") + " && echo ran >>" + l.path("log") + "\"\n  on_delete = true\n  triggered_by = [" + triggers + "]\n}\n"
}

func TestActionAfterARemoval(t *testing.T) {
	l := newLab(t)
	kept := l.file("kept", "kept", "k\n", "")
	after := "depends_on = [file.kept]"
	all := []string{kept, l.file("a", "a", "a\n", after), l.file("b", "b", "b\n", after), l.logsRemovals("file.a, file.b")}
	l.apply(l.want([]string{"file.kept: create", "file.a: create", "file.b: create", "action.command.log: run"}, all...))
	l.want(nil, all...)

	// One is removed, and the action is still declared.
	less := []string{kept, all[1], l.logsRemovals("file.a")}
	plan := l.want([]string{"file.b: delete", "action.command.log: run"}, less...)
	l.wantShown(plan, "after the removal of file.b")
	l.apply(plan)
	l.wantRuns(2)
	l.want(nil, less...)

	// All are: it is done before what it needs is removed, and only once.
	plan = l.want([]string{"file.a: delete", "action.command.log: run", "file.kept: delete"})
	l.wantShown(plan, "after the removal of file.a")
	l.apply(plan)
	l.wantRuns(3)
	l.want(nil)
	if recorded, err := l.store.Read(); err != nil || len(recorded.Actions)+len(recorded.Pending) > 0 {
		t.Errorf("got the actions %v and %v (%v), want none", recorded.Actions, recorded.Pending, err)
	}
}

func TestActionAfterARemovalFails(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create", "file.kept: create", "action.command.log: run"},
		l.file("kept", "kept", "k\n", ""), l.file("a", "a", "a\n", ""), l.logsRemovals("file.a")))
	l.check(os.Rename(l.path("kept"), l.path("moved")))
	if err := l.try(l.want([]string{"file.kept: forget", "file.a: delete", "action.command.log: run"})); err == nil || !strings.Contains(err.Error(), "action.command.log: ") {
		t.Fatalf("got %v, want the failure of the action", err)
	}
	l.wantNoFile("a")
	// It is still to do, although neither it nor its trigger is anywhere else.
	l.check(os.Rename(l.path("moved"), l.path("kept")))
	plan := l.want([]string{"action.command.log: run"})
	l.wantShown(plan, "still to do since the last apply")
	l.apply(plan)
	l.wantRuns(2)
	l.want(nil)
}

func TestActionKeptForARemoval(t *testing.T) {
	l := newLab(t)
	l.overwrite("a\n")
	l.check(os.WriteFile(l.path("kept"), nil, 0o600))
	a := l.file("a", "a", "a\n", "")
	// The file is as declared: nothing triggers the action, which is kept.
	plan := l.want([]string{"file.a: adopt", "action.command.log: refresh"}, a, l.logsRemovals("file.a"))
	l.wantShown(plan, "for the removal of file.a: only the state changes now")
	l.apply(plan)
	l.wantRuns(0)
	l.want(nil, a, l.logsRemovals("file.a"))

	without := strings.Replace(l.logsRemovals("file.a"), "on_delete = true", "", 1)
	l.wantShown(l.want([]string{"action.command.log: refresh"}, a, without), "no longer done after a removal")
	// It is no longer declared, and the file still is.
	l.apply(l.want([]string{"action.command.log: forget"}, a))
	l.want(nil, a)
	l.apply(l.want([]string{"file.a: delete"}))
	l.wantRuns(0)
}

func TestActionIsOnlyDoneAfterARemovalWhenAsked(t *testing.T) {
	l := newLab(t)
	b := l.file("b", "b", "b\n", "")
	l.apply(l.want([]string{"file.a: create", "file.b: create", "action.command.log: run"}, l.file("a", "a", "a\n", ""), b, l.logs()))
	l.apply(l.want([]string{"file.a: delete"}, b, strings.Replace(l.logs(), "file.a, ", "", 1)))
	l.apply(l.want([]string{"file.b: delete"}))
	l.wantRuns(1)
}
