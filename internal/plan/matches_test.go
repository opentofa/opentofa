// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

func matched(argument, expression string) string {
	return "lifecycle { ignore_matches = { " + argument + " = [\"" + expression + "\"] } }"
}

// updated ignores the end of a line.
var updated = matched("content", " # updated .*")

func TestIgnoredMatches(t *testing.T) {
	l := newLab(t)
	declared := func(content, more string) []string {
		return []string{l.file("a", "a", content, more+"\n  "+updated), l.file("b", "b", "b\n", ""), l.logs()}
	}
	l.apply(l.want([]string{"file.a: create", "file.b: create", "action.command.log: run"}, declared("one # updated never\n", "")...))
	l.wantRuns(1)

	// Neither the configuration nor the machine makes a change there, nor triggers.
	l.want(nil, declared("one # updated today\n", "")...)
	l.overwrite("one # updated 1\n")
	plan := l.want(nil, declared("one # updated never\n", "")...)
	l.apply(plan)
	l.wantFile("a", "one # updated 1\n")
	l.wantRuns(1)

	// Another argument leaves the text as it is, even when it changes until the apply.
	plan = l.want([]string{"file.a: update", "action.command.log: run"}, declared("one # updated never\n", `mode = "0600"`)...)
	l.wantShown(plan, "mode: 0644 -> 0600")
	l.wantNotShown(plan, "drift", "updated", "overwritten")
	l.overwrite("one # updated 2\n")
	l.apply(plan)
	l.wantFile("a", "one # updated 2\n")
	l.wantMode("a", 0o600)

	// The rest is shown, and the whole text is then written as declared.
	l.overwrite("two # updated 3\n")
	plan = l.want([]string{"file.a: update", "action.command.log: run"}, declared("one # updated never\n", `mode = "0600"`)...)
	l.wantShown(plan, "drift: changed outside of tofa", "-two # updated 3", "+one # updated never")
	l.overwrite("two # updated 4\n")
	l.apply(plan)
	l.wantFile("a", "one # updated never\n")
	plan = l.want([]string{"file.a: update", "action.command.log: run"}, declared("three # updated never\n", `mode = "0600"`)...)
	l.wantNotShown(plan, "drift")
	l.overwrite("three\n")
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
		t.Errorf("got %v, want the change to be refused", err)
	}

	// An object that is gone is made as declared.
	l.check(os.Remove(l.path("a")))
	l.apply(l.want([]string{"file.a: create", "action.command.log: run"}, declared("one # updated never\n", `mode = "0600"`)...))
	l.wantFile("a", "one # updated never\n")
}

func TestChangeOfTheExpressions(t *testing.T) {
	l := newLab(t)
	const content = "one # updated never\n"
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", content, "")))
	l.overwrite("one # updated 1\n")
	l.wantShown(l.want([]string{"file.a: update"}, l.file("a", "a", content, "")), "drift", "-one # updated 1")
	l.want(nil, l.file("a", "a", content, updated))
	l.want([]string{"file.a: update"}, l.file("a", "a", content, matched("content", "never")))
	// Once it is applied, the state has what is there.
	l.apply(l.want(nil, l.file("a", "a", content, updated)))
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", content, ""))
	l.wantNotShown(plan, "drift")
	l.wantShown(plan, "-one # updated 1", "+one # updated never")
	l.apply(plan)
	l.wantFile("a", content)
}

func TestIgnoredMatchesOfAnAttribute(t *testing.T) {
	l := newLab(t)
	link := func(target, more string) string {
		return "resource \"symlink\" \"a\" {\n  host = host.me\n  path = \"" + l.path("a") + "\"\n  target = \"" + target + "\"\n  " + more + "\n}\n"
	}
	l.apply(l.want([]string{"symlink.a: create"}, link("/app-1/current", "")))
	version := matched("target", "-[0-9]+")
	l.want(nil, link("/app-2/current", version))
	l.check(os.Remove(l.path("a")))
	l.check(os.Symlink("/app-3/current", l.path("a")))
	l.want(nil, link("/app-2/current", version))
	plan := l.want([]string{"symlink.a: update"}, link("/app-2/other", version))
	l.wantNotShown(plan, "drift")
	l.apply(plan)
	if got, err := os.Readlink(l.path("a")); err != nil || got != "/app-2/other" {
		t.Errorf("got %q (%v), want the whole declared value", got, err)
	}
}

func TestIgnoredMatchesOfAnExistingObject(t *testing.T) {
	l := newLab(t)
	l.overwrite("one # updated 1\n")
	plan := l.want([]string{"file.a: adopt"}, l.file("a", "a", "one\n", updated))
	l.wantShown(plan, "already exists: what is ignored is left as it is (content)")
	l.wantNotShown(l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", `mode = "0600"`+"\n  "+updated)), "overwritten")
	l.apply(plan)
	l.wantFile("a", "one # updated 1\n")
}

func TestIgnoredMatchesWithoutTheLastContent(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", updated)))
	l.overwrite("one # updated 1\n")
	contents := filepath.Join(l.configuration, ".tofa", "contents")
	if _, err := os.Stat(contents); err != nil {
		t.Fatal(err)
	}
	l.check(os.RemoveAll(contents))
	// The other name shows a drift, if there is one.
	l.wantNotShown(l.want([]string{"file.b: rename"}, l.file("b", "a", "one\n", updated)), "drift")
}

func TestIgnoredMatchesAndRemoval(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", updated)))
	for _, next := range []struct {
		want     []string
		declared string
	}{{[]string{"file.a: replace"}, l.file("a", "b", "one\n", updated)}, {[]string{"file.a: delete"}, ""}} {
		plan := l.want(next.want, next.declared)
		saved, err := plan.Save(l.configuration, "", nil)
		l.check(err)
		name := "a"
		if next.declared == "" {
			name = "b"
		}
		l.check(os.WriteFile(l.path(name), []byte("one # updated 1\n"), 0o644))
		l.check(saved.Check(l.want(next.want, next.declared)))
		l.apply(plan)
		l.wantNoFile(name)
	}
}

func TestExpressionsThatComeBeforeARemoval(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", "")))
	// Those that are declared are used for the former object too.
	plan := l.want([]string{"file.a: replace"}, l.file("a", "b", "one\n", updated))
	l.overwrite("one # updated 1\n")
	l.apply(plan)
	l.wantNoFile("a")

	// An apply without any change is enough for the state to have them.
	other := newLab(t)
	other.apply(other.want([]string{"file.a: create"}, other.file("a", "a", "one\n", "")))
	other.apply(other.want(nil, other.file("a", "a", "one\n", updated)))
	plan = other.want([]string{"file.a: delete"})
	other.overwrite("one # updated 1\n")
	other.apply(plan)
	other.wantNoFile("a")
}

func TestIgnoredMatchesAreNotShownWithAnotherDrift(t *testing.T) {
	matches, err := resource.Match(resource.User{}, map[string][]string{"comment": {"#.*"}})
	if err != nil {
		t.Fatal(err)
	}
	change := &Change{
		Recorded:     &state.Resource{Attributes: map[string]string{"comment": "a #1", "shell": "/bin/sh"}},
		Actual:       &resource.Object{Attributes: map[string]string{"comment": "a #2", "shell": "/bin/bash"}},
		matchedDrift: matches,
	}
	var text strings.Builder
	change.showDrift(&text)
	if want := "  drift: changed outside of tofa\n    shell: /bin/sh -> /bin/bash\n"; text.String() != want {
		t.Errorf("got %q, want %q", text.String(), want)
	}
}

func TestIgnoredMatchesOfASecret(t *testing.T) {
	l := newLab(t)
	const password = "variable \"password\" {\n  default = \"key hunter2\"\n  sensitive = true\n}\n"
	l.apply(l.want([]string{"file.a: create"}, password, strings.Replace(l.file("a", "a", "X", `mode = "0600"`), `"X"`, "var.password", 1)))
	// The secret is in the part that stays.
	public := func(mode string) string {
		return l.file("a", "a", "key public", `mode = "`+mode+`"`+"\n  "+matched("content", "(hunter2|public)"))
	}
	l.apply(l.want([]string{"file.a: update"}, public("0640")))
	l.wantFile("a", "key hunter2")
	plan := l.want([]string{"file.a: update"}, l.file("a", "a", "other", `mode = "0640"`))
	l.wantShown(plan, "is sensitive")
	l.wantNotShown(plan, "hunter2", "sha256")
}

func TestIgnoredMatchesThatChangeAtOnce(t *testing.T) {
	l := newFar(t)
	l.wrap = func(machine transport.Machine) transport.Machine {
		return busy{machine, filepath.Join(l.root, "conf")}
	}
	l.apply(l.within(20, l.conf("busy never", "rollback = 60\n"+matched("content", " never")+"\n")))
	l.wantConf("busy")
	err := l.try(l.within(20, l.conf("other", "rollback = 60\n"+matched("content", " never")+"\n")))
	if err == nil || !strings.Contains(err.Error(), "content was written and the machine already has something else") || !strings.Contains(err.Error(), "ignore_matches") || !strings.Contains(err.Error(), "undone") {
		t.Errorf("got %v, want a hint and the change to be undone", err)
	}
	l.wantConf("busy")
}

func TestIgnoredMatchesOfAnUnknownValue(t *testing.T) {
	o := newObjects(t)
	file := strings.Replace(o.secret("test_thing.a.id"), "content", matched("content", " of .*")+"\n  content", 1)
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, thing("a", `name = "a"`), file))
	o.content("id of a")
	o.apply(o.expect([]string{"test_thing.a: replace", "file.s: update"}, thing("a", `name = "b"`), file))
	o.content("id of a")
}

func TestIgnoredMatchesInASavedPlan(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", updated)))
	declared := l.file("a", "a", "two\n", updated)
	saved, err := l.want([]string{"file.a: update"}, declared).Save(l.configuration, "", nil)
	l.check(err)
	l.overwrite("one # updated 1\n")
	l.check(saved.Check(l.want([]string{"file.a: update"}, declared)))
	l.overwrite("three # updated 1\n")
	if err := saved.Check(l.want([]string{"file.a: update"}, declared)); err == nil {
		t.Error("a change of what is not ignored is not noticed")
	}
}

func TestIgnoredMatchesOfAnObject(t *testing.T) {
	o := newObjects(t)
	things := func(name, more string) string {
		return thing("a", "name = \""+name+"\"\n"+more+matched("name", " #.*"))
	}
	o.apply(o.expect([]string{"test_thing.a: create"}, things("a #1", "")))
	o.expect(nil, things("a #2", ""))
	o.expect([]string{"test_thing.a: replace"}, things("b #1", ""))
	saved, err := o.expect([]string{"test_thing.a: update"}, things("a #2", "rule { port = 80 }\n")).Save(o.configuration, "", nil)
	o.check(err)
	o.outside("a #1", `"name":"a #1"`, `"name":"a #3"`)
	o.expect(nil, things("a #2", ""))
	plan := o.expect([]string{"test_thing.a: update"}, things("a #2", "rule { port = 80 }\n"))
	o.wantNotShown(plan, "drift", "#")
	o.check(saved.Check(plan))
	described, err := plan.describe(time.Time{})
	o.check(err)
	if strings.Contains(string(described), `"drifted":true`) {
		t.Errorf("got a drift in %s", described)
	}
	o.outside("a #1", `"name":"a #3"`, `"name":"c #3"`)
	plan = o.expect([]string{"test_thing.a: replace"}, things("a #2", ""))
	o.shows(plan, "name: c #3 -> a #2")
	saved, err = plan.Save(o.configuration, "", nil)
	o.check(err)
	o.outside("a #1", `"name":"c #3"`, `"name":"c #4"`)
	o.check(saved.Check(o.expect([]string{"test_thing.a: replace"}, things("a #2", ""))))
}

func TestIgnoreMatchesErrors(t *testing.T) {
	l := newLab(t)
	ignored := func(kind, arguments, argument string) string {
		return "resource \"" + kind + "\" \"a\" {\n  host = host.me\n  " + arguments + "\n  " + matched(argument, "a") + "\n}\n"
	}
	const file = "path = \"/a\"\n  content = \"\""
	for text, want := range map[string]string{
		ignored("file", file, "colour"):                                    `no argument "colour". The arguments that can have ignored parts are: content.`,
		ignored("file", file, "path"):                                      `"path" tells which object is managed`,
		ignored("file", file, "mode"):                                      `"mode" is not a free text: ignore_changes = [mode]`,
		ignored("file", file, "validate"):                                  `"validate" is not read on the machine`,
		ignored("user", "name = \"a\"\n  groups = [\"b\"]", "groups"):      `"groups" is not a free text`,
		ignored("package", "name = \"web\"\n  version = \"1\"", "version"): "No argument of this type can have ignored parts.",
		ignored("nftables", "table = \"inet a\"\n  rules = \"\"", "table"): "are: rules.",
	} {
		if diags := Check(l.load(text)); !strings.Contains(diags.Error(), want) {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
}
