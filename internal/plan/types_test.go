// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"strings"
	"testing"
)

func TestCommandIsDoneOnceAndUndone(t *testing.T) {
	l := newLab(t)
	block := "resource \"command\" \"keys\" {\n  host = host.me\n  creates = \"" + l.path("keys") + "\"\n  create = \"echo one >> " + l.path("keys") + "\"\n"
	undo := "  delete = \"rm " + l.path("keys") + "\"\n}\n"
	plan := l.want([]string{"command.keys: create"}, block+"}\n")
	var text strings.Builder
	l.check(plan.Show(&text))
	if !strings.Contains(text.String(), "create: echo one >> ") {
		t.Errorf("got %s, want the command to be shown", text.String())
	}
	l.apply(plan)
	l.wantFile("keys", "one\n")
	l.want(nil, block+"}\n")

	// Without a command to undo it, it is only forgotten.
	l.want([]string{"command.keys: forget"})
	plan = l.want([]string{"command.keys: refresh"}, block+undo)
	l.wantShown(plan, "  delete: rm ", "for the next changes: only the state changes now")
	l.apply(plan)
	l.want(nil, block+undo)
	plan = l.want([]string{"command.keys: refresh"}, block+"}\n")
	l.wantShown(plan, "  delete: no longer set")
	l.apply(l.want([]string{"command.keys: delete"}))
	if _, err := os.Stat(l.path("keys")); err == nil {
		t.Error("the command was not undone")
	}
}

func TestCheckStopsWhatDependsOnIt(t *testing.T) {
	l := newLab(t)
	check := "resource \"check\" \"ready\" {\n  host = host.me\n  command = \"test -e " + l.path("ready") + "\"\n  timeout = 0\n}\n"
	after := l.file("a", "a", "x", "depends_on = [check.ready]")
	if err := l.try(l.want([]string{"check.ready: create", "file.a: create"}, check, after)); err == nil || !strings.Contains(err.Error(), "still not met") {
		t.Errorf("got %v, want the check to fail", err)
	}
	if _, err := os.Stat(l.path("a")); err == nil {
		t.Error("the file was written")
	}
	l.check(os.WriteFile(l.path("ready"), nil, 0o600))
	l.apply(l.want([]string{"check.ready: adopt", "file.a: create"}, check, after))
}

func TestListsAndExclusiveArguments(t *testing.T) {
	l := newLab(t)
	for text, want := range map[string]string{
		"resource \"command\" \"a\" {\n  host = host.me\n  create = \"true\"\n}\n":                                          "Either \"creates\" or \"unless\"",
		"resource \"command\" \"a\" {\n  host = host.me\n  create = \"true\"\n  creates = \"/a\"\n  unless = \"true\"\n}\n": "Either \"creates\" or \"unless\"",
		"resource \"user\" \"a\" {\n  host = host.me\n  name = \"a\"\n  groups = [\"a,b\"]\n}\n":                            "has a comma",
	} {
		if diags := Check(l.load(text)); !strings.Contains(diags.Error(), want) {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
	configuration := l.load("resource \"user\" \"a\" {\n  host = host.me\n  name = \"a\"\n  groups = [\"web\", \"adm\", \"web\"]\n}\n")
	object, _, diags := decode(configuration.Resources["user.a"])
	if diags.HasErrors() || object.Attributes["groups"] != "adm,web" {
		t.Errorf("got %+v (%v), want sorted groups", object, diags)
	}
}
