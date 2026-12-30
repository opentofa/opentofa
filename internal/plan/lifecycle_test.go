// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

const protection = "lifecycle { prevent_destroy = true }"

// refused checks that a plan is refused, with all of these texts in its errors.
func refused(t *testing.T, diags hcl.Diagnostics, want ...string) {
	t.Helper()
	if !diags.HasErrors() {
		t.Fatalf("got no error, want %q", want)
	}
	text := withoutPosition(diags).Error()
	for _, one := range want {
		if !strings.Contains(text, one) {
			t.Errorf("got %q, want %q in it", text, one)
		}
	}
}

func TestProtectedFile(t *testing.T) {
	l := newLab(t)
	at := func(name, content string) string { return l.file("a", name, content, protection) }
	l.apply(l.want([]string{"file.a: create"}, at("a", "one")))
	l.apply(l.want([]string{"file.a: update"}, at("a", "two")))

	_, diags := l.plan(at("b", "two"))
	refused(t, diags, "file.a would be deleted from me ("+l.path("a")+"), as it is declared elsewhere", "prevent_destroy = true", "tofa state rm")
	if diags[0].Subject.Start.Line != 2 {
		t.Errorf("got the position %v", diags[0].Subject)
	}
	_, diags = Destroy(l.load(at("a", "two")), l.store, l.connect)
	refused(t, diags, "file.a would be deleted,")
	l.wantFile("a", "two")

	// One that is already gone is not lost, and one that is no longer declared is not
	// protected.
	l.check(os.Rename(l.path("a"), l.path("moved")))
	l.want([]string{"file.a: replace"}, at("b", "two"))
	l.check(os.Rename(l.path("moved"), l.path("a")))
	l.apply(l.want([]string{"file.a: delete"}))
	l.wantNoFile("a")
}

func TestProtectedInstances(t *testing.T) {
	l := newLab(t)
	files := func(keys string) string {
		return "resource \"file\" \"a\" {\n  for_each = toset([" + keys + "])\n  host = host.me\n  path = \"" + l.files + "/${each.key}\"\n  content = \"\"\n  " + protection + "\n}\n"
	}
	module := func(count string) string {
		return "module \"m\" {\n  count = " + count + "\n  source = \"./m\"\n  host = host.me\n}\n"
	}
	l.check(os.Mkdir(filepath.Join(l.configuration, "m"), 0o700))
	l.check(os.WriteFile(filepath.Join(l.configuration, "m", "main.hcl"), []byte("variable \"host\" { type = host }\nresource \"file\" \"b\" {\n  host = var.host\n  path = \""+l.path("c")+"\"\n  content = \"\"\n  "+protection+"\n}\n"), 0o600))

	l.apply(l.want([]string{`file.a["a"]: create`, `file.a["b"]: create`, "module.m[0].file.b: create"}, files(`"a", "b"`), module("1")))
	_, diags := l.plan(files(`"a"`), module("1"))
	refused(t, diags, `file.a["b"] would be deleted,`)
	_, diags = l.plan(files(""), module("0"))
	if refused(t, diags, `file.a["a"]`, `file.a["b"]`, "module.m[0].file.b"); len(diags) != 3 {
		t.Errorf("got %v", diags)
	}
	// The files of the module are not there to tell.
	l.check(os.Remove(filepath.Join(l.configuration, "m", "main.hcl")))
	_, diags = l.plan(files(`"a", "b"`), module("0"))
	refused(t, diags, "module.m[0].file.b would be deleted, and its module cannot be read", "No configuration file")
	l.want([]string{"module.m[0].file.b: delete"}, files(`"a", "b"`))
}

func TestProtectedObject(t *testing.T) {
	o := newObjects(t)
	protected := func(name, more string) string { return thing("a", "name = "+name+"\n"+more+"\n"+protection) }
	o.apply(o.expect([]string{"test_thing.a[0]: create", "test_thing.a[1]: create"}, protected(`"a${count.index}"`, "count = 2")))
	o.apply(o.expect([]string{"test_thing.a[0]: update", "test_thing.a[1]: update"}, protected(`"a${count.index}"`, "count = 2\nsize = 1")))

	_, diags := o.planned(New, false, protected(`"b${count.index}"`, "count = 2\nsize = 1"))
	refused(t, diags, "test_thing.a[0] would be deleted and made again, for the change of name")
	_, diags = o.planned(New, false, protected(`"a${count.index}"`, "count = 1\nsize = 1"))
	refused(t, diags, "test_thing.a[1] would be deleted,")
	_, diags = o.planned(Destroy, true, protected(`"a${count.index}"`, "count = 2\nsize = 1"))
	refused(t, diags, "test_thing.a[0]", "test_thing.a[1]")
	o.expect([]string{"test_thing.a[1]: delete", "test_thing.a[0]: delete"})
}

// TestProtectedFileOfAnUnknownPath moves a file to a path that only the apply knows.
func TestProtectedFileOfAnUnknownPath(t *testing.T) {
	o := newObjects(t)
	moved := func(path string) string {
		return "resource \"file\" \"s\" {\n  host = host.me\n  path = " + path + "\n  content = \"x\"\n  " + protection + "\n}"
	}
	o.apply(o.expect([]string{"file.s: create"}, moved(`"`+o.path("s")+`"`)))
	plan := o.expect([]string{"test_thing.a: create", "file.s: update"}, thing("a", `name = "a"`), moved(`"`+o.files+`/${test_thing.a.id}"`))
	if err := o.try(plan); err == nil || !strings.Contains(err.Error(), "file.s would be deleted from me") {
		t.Errorf("got %v, want the file to be protected", err)
	}
	o.content("x")
}

const sparing = "lifecycle { destroy = false }"

func (l *lab) wantSpared(address string, want bool) {
	l.Helper()
	saved, err := l.store.Read()
	l.check(err)
	got := false
	if one := saved.Resources[address]; one != nil {
		got = one.Spared
	} else if one := saved.Objects[address]; one != nil {
		got = one.Spared
	} else {
		l.Errorf("%s is not in the state", address)
	}
	if got != want {
		l.Errorf("%s: got spared %t, want %t", address, got, want)
	}
}

func TestSparedFile(t *testing.T) {
	l := newLab(t)
	spared := func(name string) string { return l.file("a", name, "x", sparing) }
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "x", "")))
	l.wantSpared("file.a", false)
	// Only the state changes, which the next apply does.
	l.apply(l.want(nil, spared("a")))
	l.wantSpared("file.a", true)

	plan := l.want([]string{"file.a: replace"}, spared("b"))
	l.wantShown(plan, l.path("a")+" on me is left as it is, as destroy = false tells")
	l.apply(plan)
	l.wantFile("a", "x")
	l.wantFile("b", "x")

	// The state still has it once the file no longer does.
	plan = l.want([]string{"file.a: forget"})
	l.wantShown(plan, "not deleted, as destroy = false tells: only the state changes")
	l.apply(plan)
	l.wantFile("b", "x")
	l.want(nil)

	// What the block tells comes first, even without another apply.
	l.apply(l.want([]string{"file.a: adopt"}, spared("b")))
	repeated := func(count, more string) string { return l.file("a", "b", "x", more+"\n  count = "+count) }
	l.want([]string{"file.a[0]: rename"}, repeated("1", ""))
	l.apply(l.want([]string{"file.a: delete"}, repeated("0", "")))
	l.wantNoFile("b")
}

func TestSparedFileOfADestroy(t *testing.T) {
	l := newLab(t)
	files := []string{l.file("a", "a", "x", sparing), l.file("b", "b", "x", "")}
	l.apply(l.want([]string{"file.a: create", "file.b: create"}, files...))
	plan, diags := Destroy(l.load(files...), l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.apply(plan)
	l.check(plan.Close())
	l.wantFile("a", "x")
	l.wantNoFile("b")
	l.want(nil)
}

func TestSparedPackageIsNotPruned(t *testing.T) {
	s := newServer(t)
	lib := strings.Replace(libPackage, "}\n", "  "+sparing+"\n}\n", 1)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.apply(s.want([]string{"package.lib: adopt"}, webPackage, lib))
	s.apply(s.want([]string{"package.web: delete", "package.lib: forget"}))
	s.wantInstalled("lib", true)
}

func TestSparedObject(t *testing.T) {
	o := newObjects(t)
	spared := func(name string) string { return thing("a", "name = \""+name+"\"\n"+sparing) }
	left := func(name string) {
		t.Helper()
		if _, err := os.Stat(providertest.Path(o.dir, name)); err != nil {
			t.Error(err)
		}
	}
	o.apply(o.expect([]string{"test_thing.a: create"}, thing("a", `name = "a"`)))
	o.apply(o.expect(nil, spared("a")))
	o.wantSpared("test_thing.a", true)

	// Without another object, the state keeps the former one.
	if err := o.try(o.expect([]string{"test_thing.a: replace"}, spared("refused"))); err == nil || !strings.Contains(err.Error(), "This name is refused") {
		t.Errorf("got %v", err)
	}
	o.expect(nil, spared("a"))

	plan := o.expect([]string{"test_thing.a: replace"}, spared("b"))
	o.shows(plan, "left as it is, as destroy = false tells, and another one is made, for the change of: name")
	saved, err := plan.Save(o.configuration, "", nil)
	o.check(err)
	if !strings.Contains(string(saved.JSON), `"spared":true`) {
		t.Errorf("got %s", saved.JSON)
	}
	if err := saved.Check(o.expect([]string{"test_thing.a: replace"}, thing("a", `name = "b"`))); err == nil {
		t.Error("a plan that deletes the former object is taken for the saved one")
	}
	o.apply(o.expect([]string{"test_thing.a: replace"}, spared("b")))
	left("a")
	o.shows(o.expect([]string{"test_thing.a: forget"}), "not deleted, as destroy = false tells")
	plan, diags := o.planned(Destroy, true, spared("b"))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.same(plan, []string{"test_thing.a: forget"})
	o.apply(plan)
	left("b")
	o.expect(nil)
}

func removed(from, destroy string) string {
	return "removed {\n  from = " + from + "\n  lifecycle { destroy = " + destroy + " }\n}\n"
}

func TestRemovedBlock(t *testing.T) {
	l := newLab(t)
	l.check(os.Mkdir(filepath.Join(l.configuration, "m"), 0o700))
	module := func(resources ...string) {
		l.check(os.WriteFile(filepath.Join(l.configuration, "m", "main.hcl"), []byte("variable \"host\" { type = host }\n"+strings.ReplaceAll(strings.Join(resources, ""), "host.me", "var.host")), 0o600))
	}
	const call = "module \"m\" {\n  count = 1\n  source = \"./m\"\n  host = host.me\n}\n"
	module(l.file("b", "b", "x", ""), l.file("c", "c", "x", ""))
	all := l.file("a", "a${count.index}", "x", "count = 2")
	all = strings.ReplaceAll(all, "$${", "${")
	l.apply(l.want([]string{"file.a[0]: create", "file.a[1]: create", "module.m[0].file.b: create", "module.m[0].file.c: create"}, all, call))

	_, diags := l.plan(all, call, removed("file.a", "false"), removed("module.m", "false"), removed("module.m.file.b", "false"))
	if refused(t, diags, "file.a is declared at", "module.m is declared at", "module.m.file.b is declared at"); len(diags) != 3 {
		t.Errorf("got %v", diags)
	}
	refused(t, Check(l.load(all, call, removed("file.a", "false"))), "file.a is declared at")

	// All the instances are forgotten; the closest block counts.
	l.want([]string{"module.m[0].file.c: delete", "module.m[0].file.b: forget", "file.a[1]: forget", "file.a[0]: forget"},
		removed("file.a", "false"), removed("module.m", "false"), removed("module.m.file.c", "true"))
	// A module tells it for its own resources.
	module(l.file("c", "c", "x", ""), removed("file.b", "false"))
	l.apply(l.want([]string{"module.m[0].file.b: forget"}, all, call))
	l.wantFile("b", "x")
	plan, diags := Destroy(l.load(call, removed("file.a", "false")), l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.apply(plan)
	l.check(plan.Close())
	l.wantFile("a0", "x")
	l.wantNoFile("c")
	l.want(nil, removed("file.a", "false"))
}
