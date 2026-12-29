// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// question declares a command whose test only has an answer once the file a
// is there.
func (l *lab) question() string {
	return fmt.Sprintf("resource \"command\" \"q\" {\n  host = host.me\n  unless = \"test -e %s || { echo stopped >&2; exit 75; }; test -e %s\"\n  create = \"echo ran >>%[2]s\"\n  delete = \"rm %[2]s\"\n  depends_on = [file.a]\n}\n",
		l.path("a"), l.path("done"))
}

func TestCommandThatCannotTell(t *testing.T) {
	l := newLab(t)
	declared := []string{l.file("a", "a", "a\n", ""), l.question()}
	plan := l.want([]string{"file.a: create", "command.q: create"}, declared...)
	l.wantShown(plan, "cannot tell whether it is done: sh: exit status 75: stopped")
	l.apply(plan)
	l.wantFile("done", "ran\n")
	l.want(nil, declared...)

	// Its file is repaired: the command is still done, and is not done again.
	l.check(os.Remove(l.path("a")))
	plan = l.want([]string{"file.a: create"}, declared...)
	l.wantShown(plan, "command.q on me: to check", "Plan: 1 to create.")
	l.apply(plan)
	l.wantFile("done", "ran\n")
	l.want(nil, declared...)
	if recorded, err := l.store.Read(); err != nil || len(recorded.Resources) != 2 {
		t.Errorf("got %v (%v), want both resources", recorded.Resources, err)
	}

	// It is done again when the apply finds that it no longer is.
	l.check(os.Remove(l.path("a")))
	l.check(os.Remove(l.path("done")))
	l.apply(l.want([]string{"file.a: create"}, declared...))
	l.wantFile("done", "ran\n")
}

func TestCommandDoneBeforeItCouldTell(t *testing.T) {
	l := newLab(t)
	l.check(os.WriteFile(l.path("done"), []byte("before\n"), 0o600))
	l.apply(l.want([]string{"file.a: create", "command.q: create"}, l.file("a", "a", "a\n", ""), l.question()))
	l.wantFile("done", "before\n")
	// It was not done by tofa, which does not undo it.
	l.want([]string{"command.q: forget", "file.a: delete"})
}

func TestCommandThatCannotTellAlone(t *testing.T) {
	l := newLab(t)
	alone := strings.Replace(l.question(), "depends_on = [file.a]", "", 1)
	for _, declared := range [][]string{{alone}, {alone, l.file("b", "b", "b\n", "")}} {
		_, diags := l.plan(declared...)
		wantDetail(t, diags, "cannot tell whether it is done: sh: exit status 75: stopped")
	}
	// Nor is it taken for undone when it is to be removed.
	l.overwrite("a\n")
	l.apply(l.want([]string{"command.q: create"}, alone))
	l.check(os.Remove(l.path("a")))
	_, diags := l.plan()
	wantDetail(t, diags, "cannot tell whether it is done")
}

func TestUnansweredInASavedPlan(t *testing.T) {
	l := newLab(t)
	declared := []string{l.file("a", "a", "a\n", ""), l.question()}
	l.apply(l.want([]string{"file.a: create", "command.q: create"}, declared...))
	l.check(os.Remove(l.path("a")))
	plan := l.want([]string{"file.a: create"}, declared...)
	text, err := plan.describe(time.Now())
	l.check(err)
	var shown description
	l.check(json.Unmarshal(text, &shown))
	if len(shown.Changes) != 2 || !shown.Changes[1].Unanswered || shown.Changes[1].Action != None {
		t.Errorf("got %s, want the command to check", text)
	}
}
