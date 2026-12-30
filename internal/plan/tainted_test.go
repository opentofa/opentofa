// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
)

// change changes the state as a command would.
func (l *lab) change(edit func(*state.State)) {
	l.Helper()
	unlock, err := l.store.Lock()
	l.check(err)
	defer func() { l.check(unlock()) }()
	saved, err := l.store.Read()
	l.check(err)
	edit(saved)
	l.check(l.store.Write(saved))
}

func TestTaintedFile(t *testing.T) {
	l := newLab(t)
	a, b := l.file("a", "a", "x", ""), l.file("b", "b", "x", triggeredBy("file.a"))
	l.apply(l.want([]string{"file.a: create", "file.b: create"}, a, b))
	// Another object has another inode.
	before, err := os.Stat(l.path("a"))
	l.check(err)
	kept, err := os.Open(l.path("a"))
	l.check(err)
	defer func() { l.check(kept.Close()) }()
	l.change(func(saved *state.State) { saved.Resources["file.a"].Tainted = true })

	plan := l.want([]string{"file.a: replace", "file.b: replace"}, a, b)
	l.wantShown(plan, "file.a on me: replace\n  deleted and made again, as it is tainted\n", "deleted and made again, for the change of: file.a\n")
	saved, err := plan.Save(l.configuration, "", nil)
	l.check(err)
	if !strings.Contains(string(saved.JSON), `"replace_reason":"tainted"`) {
		t.Errorf("got %s, want the reason", saved.JSON)
	}
	l.apply(plan)
	after, err := os.Stat(l.path("a"))
	l.check(err)
	if os.SameFile(before, after) {
		t.Error("got the same file, want another one")
	}
	l.want(nil, a, b)

	// The plan that was saved is no longer the one of what is there.
	if err := saved.Check(l.want(nil, a, b)); err == nil {
		t.Error("got no error, want the saved plan refused")
	}
}

func TestTaintedAndAbsent(t *testing.T) {
	l := newLab(t)
	a := l.file("a", "a", "x", "")
	l.apply(l.want([]string{"file.a: create"}, a))
	l.change(func(saved *state.State) { saved.Resources["file.a"].Tainted = true })
	l.check(os.Remove(l.path("a")))
	l.apply(l.want([]string{"file.a: create"}, a))
	l.want(nil, a)
}

func TestTaintedIsProtected(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "x", "")))
	l.change(func(saved *state.State) { saved.Resources["file.a"].Tainted = true })
	_, diags := l.plan(l.file("a", "a", "x", "lifecycle { prevent_destroy = true }"))
	refused(t, diags, "would be deleted and made again, as it is tainted, and its lifecycle has prevent_destroy")
	_, diags = l.plan(l.file("a", "a", "x", "lifecycle { destroy = false }"))
	refused(t, diags, "destroy = false leaves it there", "tofa untaint file.a")
	directory := "resource \"directory\" \"d\" {\n  host = host.me\n  path = \"" + l.files + "\"\n}\n"
	l.change(func(saved *state.State) { saved.Resources["file.a"].Tainted = false })
	l.apply(l.want([]string{"directory.d: adopt"}, l.file("a", "a", "x", ""), directory))
	l.change(func(saved *state.State) { saved.Resources["directory.d"].Tainted = true })
	_, diags = l.plan(l.file("a", "a", "x", ""), directory)
	refused(t, diags, "was there before it was managed", "tofa untaint directory.d")
	l.wantFile("a", "x")
}

func TestTaintedObject(t *testing.T) {
	o := newObjects(t)
	a, b := thing("a", "name = \"a\""), thing("b", "name = \"b\"\n"+first)
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, a, b))
	path := providertest.Path(o.dir, "a")
	kept, err := os.Open(path)
	o.check(err)
	defer func() { o.check(kept.Close()) }()
	before, err := kept.Stat()
	o.check(err)
	o.change(func(saved *state.State) { saved.Objects["test_thing.b"].Tainted = true })
	plan := o.expect([]string{"test_thing.b: replace", "test_thing.b (former object): delete"}, a, b)
	o.shows(plan, "is deleted, as it is tainted")

	o.change(func(saved *state.State) {
		saved.Objects["test_thing.a"].Tainted, saved.Objects["test_thing.b"].Tainted = true, false
	})
	plan = o.expect([]string{"test_thing.a: replace"}, a, b)
	o.shows(plan, "test_thing.a: replace\n  deleted and made again, as it is tainted\n")
	o.apply(plan)
	after, err := os.Stat(path)
	o.check(err)
	if os.SameFile(before, after) {
		t.Error("got the same object, want another one")
	}
	o.expect(nil, a, b)
}
