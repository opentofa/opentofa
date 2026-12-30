// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const first = "lifecycle { create_before_destroy = true }"

// done applies a plan and returns the addresses of the changes, in the order in which
// they were made.
func (o *objects) done(plan *Plan) []string {
	o.Helper()
	var list []string
	unlock, err := o.store.Lock()
	o.check(err)
	defer func() { o.check(unlock()) }()
	o.check(plan.Apply(func(c *Change) { list = append(list, c.Address) }))
	return list
}

func (o *objects) inOrder(list []string, want ...string) {
	o.Helper()
	at := -1
	for _, one := range want {
		next := slices.Index(list, one)
		if next <= at {
			o.Errorf("got the order %q, want %q in it", list, want)
			return
		}
		at = next
	}
}

func TestCreateObjectFirst(t *testing.T) {
	o := newObjects(t)
	blocks := func(name, more string) []string {
		return []string{
			thing("base", `name = "base`+name+`"`),
			thing("a", "name = \""+name+"\"\ndepends_on = [test_thing.base]\n"+first),
			o.secret("test_thing.a.id"),
			"action \"command\" \"note\" {\n  host = host.me\n  command = \"true\"\n  triggered_by = [test_thing.a]\n}",
			more,
		}
	}
	o.apply(o.expect([]string{"test_thing.base: create", "test_thing.a: create", "file.s: create", "action.command.note: run"}, blocks("a", "")...))
	const formerA, formerBase = "test_thing.a (former object)", "test_thing.base (former object)"
	plan := o.expect([]string{"test_thing.base: replace", "test_thing.a: replace", "file.s: update", "action.command.note: run", formerA + ": delete", formerBase + ": delete"}, blocks("b", "")...)
	o.shows(plan, "the new one is made first, then "+formerA+" is deleted, for the change of: name")
	o.shows(plan, "then "+formerBase+" is deleted, as create_before_destroy of test_thing.a needs")
	list := o.done(plan)
	o.inOrder(list, "test_thing.base", "test_thing.a", "file.s", formerA, formerBase)
	o.inOrder(list, "test_thing.a", "action.command.note", formerA)
	for name, want := range map[string]bool{"a": false, "basea": false, "b": true, "baseb": true} {
		o.wantMade(name, want)
	}
	o.content("id of b")
	o.expect(nil, blocks("b", "")...)
}

func TestCreateFirstAndFail(t *testing.T) {
	o := newObjects(t)
	a := func(name string) string { return thing("a", "name = \""+name+"\"\n"+first) }
	b := func(name string) string { return thing("b", "name = \""+name+"\"\ndepends_on = [test_thing.a]") }
	o.apply(o.expect([]string{"test_thing.a: create"}, a("a")))

	// Without another object, nothing changed.
	o.fails(o.expect([]string{"test_thing.a: replace", "test_thing.a (former object): delete"}, a("refused")), "This name is refused", "changes not made because of a failure: 1")
	o.wantMade("a", true)
	o.expect(nil, a("a"))

	// The former object stays until what depends on the new one is there.
	o.fails(o.expect([]string{"test_thing.a: replace", "test_thing.b: create", "test_thing.a (former object): delete"}, a("c"), b("refused")), "This name is refused")
	o.wantMade("a", true)
	o.wantMade("c", true)
	// Another one can be replaced before it is deleted.
	plan := o.expect([]string{"test_thing.a: replace", "test_thing.b: create", "test_thing.a (former object): delete", "test_thing.a (former object 2): delete"}, a("d"), b("b"))
	o.inOrder(o.done(plan), "test_thing.a", "test_thing.b", "test_thing.a (former object)")
	for name, want := range map[string]bool{"a": false, "c": false, "d": true} {
		o.wantMade(name, want)
	}

	// An object that is not finished does not hide the former one.
	o.fails(o.expect([]string{"test_thing.a: replace", "test_thing.b: delete", "test_thing.a (former object): delete"}, a("half")), "not finished")
	o.wantMade("d", true)
	o.apply(o.expect([]string{"test_thing.b: delete", "test_thing.a: delete", "test_thing.a (former object): delete"}))
	o.wantMade("d", false)
	o.wantMade("half", false)
}

// TestCreateFirstAndRemove removes in the same plan what the former object needs, and
// something that needed it.
func TestCreateFirstAndRemove(t *testing.T) {
	o := newObjects(t)
	a := func(name, more string) string { return thing("a", "name = \""+name+"\"\n"+more+first) }
	o.apply(o.expect([]string{"test_thing.base: create", "test_thing.a: create", "test_thing.c: create"},
		thing("base", `name = "base"`), a("a", "depends_on = [test_thing.base]\n"), thing("c", "name = \"c\"\ndepends_on = [test_thing.a]")))
	plan := o.expect([]string{"test_thing.a: replace", "test_thing.c: delete", "test_thing.a (former object): delete", "test_thing.base: delete"}, a("b", ""))
	o.inOrder(o.done(plan), "test_thing.a", "test_thing.c", "test_thing.a (former object)", "test_thing.base")
	o.expect(nil, a("b", ""))
}

func TestCreateFileFirst(t *testing.T) {
	l := newLab(t)
	a := func(name string) string { return l.file("a", name, "x", first) }
	b := l.file("b", "b", "${file.a.path}", "")
	b = strings.Replace(b, "$${", "${", 1)
	l.apply(l.want([]string{"file.a: create", "file.b: create"}, a("a"), b))
	plan := l.want([]string{"file.a: replace", "file.b: update", "file.a (former object): delete"}, a("a2"), b)
	l.wantShown(plan, "the new one is made first, then file.a (former object) is deleted", l.path("a")+" will be deleted")
	saved, err := plan.Save(l.configuration, "", nil)
	l.check(err)
	if err := saved.Check(l.want([]string{"file.a: replace", "file.b: update"}, l.file("a", "a2", "x", ""), b)); err == nil {
		t.Error("a plan with another order is taken for the saved one")
	}
	l.apply(plan)
	l.wantNoFile("a")
	l.wantFile("a2", "x")
	l.wantFile("b", l.path("a2"))
	l.want(nil, a("a2"), b)

	// A change of the former object is noticed, and it is not deleted.
	plan = l.want([]string{"file.a: replace", "file.b: update", "file.a (former object): delete"}, a("a3"), b)
	l.check(os.WriteFile(l.path("a2"), []byte("by hand"), 0o600))
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
		t.Errorf("got %v", err)
	}
	l.wantFile("a2", "by hand")
	l.wantFile("a3", "x")
	plan = l.want([]string{"file.a (former object): delete"}, a("a3"), b)
	l.wantShown(plan, "drift: changed outside of tofa")
	l.apply(plan)
	l.wantNoFile("a2")

	// Coming back to its place, the former object is the declared one again.
	_, diags := l.plan("resource \"directory\" \"d\" {\n  host = host.me\n  path = \""+l.files+"/d\"\n  "+first+"\n}\n", l.file("z", "z", "", "lifecycle {\n    create_before_destroy = true\n    replace_triggered_by = [file.b]\n  }"), a("a3"), b)
	refused(t, diags, "cannot also have create_before_destroy")
}

func TestCreateDirectoryFirstInside(t *testing.T) {
	l := newLab(t)
	directory := func(path string) string {
		return "resource \"directory\" \"d\" {\n  host = host.me\n  path = \"" + l.files + path + "\"\n  " + first + "\n}\n"
	}
	l.apply(l.want([]string{"directory.d: create"}, directory("/d")))
	_, diags := l.plan(directory("/d/inside"))
	refused(t, diags, "Cannot create the new object first", "/d/inside is inside")
	l.want([]string{"directory.d: replace", "directory.d (former object): delete"}, directory("/d2"))
}

// TestCreateFileFirstWhereTheApplyTells moves a file to a path that only the apply knows.
func TestCreateFileFirstWhereTheApplyTells(t *testing.T) {
	o := newObjects(t)
	file := func(path string) string {
		return "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + path + "\"\n  content = \"x\"\n  " + first + "\n}"
	}
	o.apply(o.expect([]string{"file.s: create"}, file(o.path("s"))))
	later := file(o.files + "/${test_thing.a.id}")
	plan := o.expect([]string{"test_thing.a: create", "file.s: update", "file.s (former object): delete"}, thing("a", `name = "a"`), later)
	o.shows(plan, "will be deleted if another object is made")
	o.apply(plan)
	o.wantNoFile("s")
	o.wantFile("id of a", "x")

	// The path is known later, and is the same.
	o.apply(o.expect([]string{"file.s: replace", "file.s (former object): delete", "test_thing.a: delete"}, file(o.path("s"))))
	o.wantFile("s", "x")
}

func TestFormerOf(t *testing.T) {
	for address, want := range map[string]string{
		"file.a": "", "file.a (former object)": "file.a", `module.m["(former object)"].file.a (former object 12)`: `module.m["(former object)"].file.a`,
		`file.a["(former object)"]`: "",
	} {
		if got := formerOf(address); got != want {
			t.Errorf("%s: got %q, want %q", address, got, want)
		}
	}
}

func TestCreatedFirst(t *testing.T) {
	l := newLab(t)
	c := l.load(l.file("a", "a", "", ""), l.file("b", "b", "", "depends_on = [file.a]"), l.file("c", "c", "", "depends_on = [file.b]\n  "+first), l.file("d", "d", "", "depends_on = [file.c]"))
	got := createdFirst(c)
	if len(got) != 3 || got["file.a"] != "file.c" || got["file.b"] != "file.c" || got["file.c"] != "file.c" {
		t.Errorf("got %v", got)
	}
}

// TestCreateFirstElsewhereInWaves moves a file to a machine of the second wave: the former
// one, on a machine of the first wave, is deleted after it.
func TestCreateFirstElsewhereInWaves(t *testing.T) {
	l := newLab(t)
	onA, onB := l.remote("a"), l.remote("b")
	moved := func(host string) string {
		return "resource \"file\" \"moved\" {\n  host = host." + host + "\n  path = \"/motd\"\n  content = \"\"\n  depends_on = [file.first]\n  " + first + "\n}\n"
	}
	other := func(content string) string {
		return host("a", "a") + host("b", "b") + "resource \"file\" \"first\" {\n  host = host.a\n  path = \"/first\"\n  content = \"" + content + "\"\n}\n"
	}
	l.apply(l.want([]string{"file.first: create", "file.moved: create"}, other("1"), moved("a")))
	plan := l.want([]string{"file.first: update", "file.moved: replace", "file.moved (former object): delete"}, other("2"), moved("b"))
	plan.WaveSize = 1
	l.apply(plan)
	l.wantExists(onA, false)
	l.wantExists(onB, true)
	l.want(nil, other("2"), moved("b"))
}
