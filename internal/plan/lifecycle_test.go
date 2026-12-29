// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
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
