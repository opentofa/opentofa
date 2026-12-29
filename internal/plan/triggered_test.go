// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func triggeredBy(list string) string {
	return "lifecycle { replace_triggered_by = [" + list + "] }"
}

func TestReplaceTriggeredByFile(t *testing.T) {
	l := newLab(t)
	a := func(content, mode string) string { return l.file("a", "a", content, "mode = \""+mode+"\"") }
	b := l.file("b", "b", "x", triggeredBy("file.a"))
	c := l.file("c", "c", "x", triggeredBy("file.a.content"))
	d := l.file("d", "d", "x", triggeredBy("file.b"))
	l.apply(l.want([]string{"file.a: create", "file.b: create", "file.c: create", "file.d: create"}, a("1", "0600"), b, c, d))
	plan := l.want([]string{"file.a: update", "file.b: replace", "file.d: replace"}, a("1", "0644"), b, c, d)
	l.wantShown(plan, "deleted and made again, for the change of: file.a\n", "deleted and made again, for the change of: file.b\n")
	l.apply(plan)
	l.want(nil, a("1", "0644"), b, c, d)

	plan = l.want([]string{"file.a: update", "file.b: replace", "file.c: replace", "file.d: replace"}, a("2", "0644"), b, c, d)
	l.wantShown(plan, "for the change of: file.a.content")
	saved, err := plan.Save(l.configuration, "", nil)
	l.check(err)
	if !strings.Contains(string(saved.JSON), `"triggered_by":["file.a.content"`) {
		t.Errorf("got %s", saved.JSON)
	}
	l.check(saved.Check(l.want([]string{"file.a: update", "file.b: replace", "file.c: replace", "file.d: replace"}, a("2", "0644"), b, c, d)))
	l.apply(plan)
	l.wantFile("c", "x")
	saved2, err := l.store.Read()
	l.check(err)
	if one := saved2.Resources["file.c"]; len(one.Versions) != 1 || one.Adopted {
		t.Errorf("got %+v", one)
	}
}

func TestReplaceTriggeredByInstance(t *testing.T) {
	l := newLab(t)
	files := func(one string) string {
		return "resource \"file\" \"a\" {\n  for_each = { x = \"" + one + "\", y = \"2\" }\n  host = host.me\n  path = \"" + l.files + "/${each.key}\"\n  content = each.value\n}\n" +
			"resource \"file\" \"b\" {\n  for_each = toset([\"x\", \"y\"])\n  host = host.me\n  path = \"" + l.files + "/b${each.key}\"\n  content = \"\"\n  " + triggeredBy("file.a[each.key].content") + "\n}\n" +
			l.file("all", "all", "", triggeredBy("file.a")) + l.file("y", "only", "", triggeredBy(`file.a["y"]`))
	}
	l.apply(l.want([]string{`file.a["x"]: create`, `file.a["y"]: create`, "file.all: create", `file.b["x"]: create`, `file.b["y"]: create`, "file.y: create"}, files("1")))
	l.want([]string{`file.a["x"]: update`, "file.all: replace", `file.b["x"]: replace`}, files("3"))
}

// TestReplaceTriggeredIsWritten checks that an object is really deleted, with what was
// ignored.
func TestReplaceTriggeredIsWritten(t *testing.T) {
	l := newLab(t)
	b := l.file("b", "b", "declared", "lifecycle {\n    ignore_changes = [content]\n    replace_triggered_by = [file.a]\n  }")
	l.apply(l.want([]string{"file.a: create", "file.b: create"}, l.file("a", "a", "1", ""), b))
	l.check(os.WriteFile(l.path("b"), []byte("by hand"), 0o600))
	// While it is open, no other file can have its number.
	former, err := os.Open(l.path("b"))
	l.check(err)
	defer func() { l.check(former.Close()) }()
	before, err := former.Stat()
	l.check(err)
	l.want(nil, l.file("a", "a", "1", ""), b)
	l.apply(l.want([]string{"file.a: update", "file.b: replace"}, l.file("a", "a", "2", ""), b))
	l.wantFile("b", "declared")
	after, err := os.Stat(l.path("b"))
	l.check(err)
	if os.SameFile(before, after) {
		t.Error("the file is the same one")
	}
}

func TestReplaceTriggeredErrors(t *testing.T) {
	l := newLab(t)
	a := l.file("a", "a", "1", "")
	for name, tt := range map[string]struct{ block, want string }{
		"no such argument": {l.file("b", "b", "", triggeredBy("file.a.size")), `has no argument "size"`},
		"a part":           {l.file("b", "b", "", triggeredBy("file.a.content.x")), "only a whole argument of file.a can be named"},
		"spared":           {l.file("b", "b", "", "lifecycle {\n    destroy = false\n    replace_triggered_by = [file.a]\n  }"), "destroy = false cannot leave it there"},
		"a check":          {"resource \"check\" \"b\" {\n  host = host.me\n  command = \"true\"\n  " + triggeredBy("file.a") + "\n}\n", "Nothing deletes a check"},
	} {
		t.Run(name, func(t *testing.T) {
			refused(t, Check(l.load(a, tt.block)), "Invalid replace_triggered_by", tt.want)
		})
	}

	l.apply(l.want([]string{"file.a: create", "file.c: create"}, a, l.file("c", "c", "x", "")))
	_, diags := l.plan(l.file("a", "a", "2", ""), l.file("c", "c", "x", "lifecycle {\n    prevent_destroy = true\n    replace_triggered_by = [file.a]\n  }"))
	refused(t, diags, "file.c would be deleted and made again, for the change of file.a,")
}

func TestReplaceTriggeredPackage(t *testing.T) {
	s := newServer(t)
	a := func(content string) string { return s.file("a", "a", content, "") }
	web := strings.Replace(webPackage, "}\n", "  "+triggeredBy("file.a")+"\n}\n", 1)
	s.apply(s.want([]string{"file.a: create", "package.web: create"}, a("1"), web))
	s.put("program", "damaged\n")
	s.apply(s.want([]string{"file.a: update", "package.web: replace"}, a("2"), web))
	if content, err := os.ReadFile(filepath.Join(s.dir, "program")); err != nil || string(content) != "program\n" {
		s.Errorf("got %q (%v)", content, err)
	}
	// What came with it is still removed with it.
	s.apply(s.want([]string{"package.web: delete", "file.a: delete"}))
	s.wantInstalled("lib", false)

	// One that was there before is not deleted.
	s.put("app", "1.0\n")
	app := strings.ReplaceAll(web, `"web"`, `"app"`)
	s.apply(s.want([]string{"file.a: create", "package.app: adopt"}, a("1"), app))
	_, diags := s.plan(a("2"), app)
	refused(t, diags, "Cannot replace package.app", "was there before")
}

func TestReplaceTriggeredObject(t *testing.T) {
	o := newObjects(t)
	a := func(more string) string { return thing("a", "name = \"a\"\n"+more) }
	b := thing("b", "name = \"b\"\n"+triggeredBy("test_thing.a"))
	c := thing("c", "name = \"c\"\n"+triggeredBy("test_thing.a.size"))
	d := thing("d", "name = \"d\"\n"+triggeredBy("test_thing.b.id"))
	file := "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + o.path("s") + "\"\n  content = \"\"\n  " + triggeredBy("test_thing.a.rule") + "\n}\n"
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create", "test_thing.b: create", "test_thing.c: create", "test_thing.d: create"}, a("size = 1"), b, c, d, file))

	plan := o.expect([]string{"test_thing.a: update", "file.s: replace", "test_thing.b: replace", "test_thing.d: replace"}, a("size = 1\nrule { port = 80 }"), b, c, d, file)
	o.shows(plan, "deleted and made again, for the change of: test_thing.a\n")
	o.shows(plan, "deleted and made again, for the change of: test_thing.a.rule\n")
	o.apply(plan)
	o.expect(nil, a("size = 1\nrule { port = 80 }"), b, c, d, file)
	o.expect([]string{"test_thing.a: update", "test_thing.b: replace", "test_thing.c: replace", "test_thing.d: replace"}, a("size = 2\nrule { port = 80 }"), b, c, d, file)

	_, diags := o.planned(New, false, a(""), thing("b", "name = \"b\"\n"+triggeredBy("test_thing.a.missing")))
	refused(t, diags, "Invalid replace_triggered_by", `no argument "missing"`)
	_, diags = o.planned(New, false, file, thing("b", "name = \"b\"\n"+triggeredBy("file.s")), a(""))
	refused(t, diags, "test_thing.b belongs to a provider", "file.s, which is on a machine")
}
