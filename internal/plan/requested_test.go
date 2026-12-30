// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// sameFile tells whether a file is still the one that was opened: another object has another
// inode.
func sameFile(t *testing.T, path string, before *os.File) bool {
	t.Helper()
	was, err := before.Stat()
	if err != nil {
		t.Fatal(err)
	}
	is, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return os.SameFile(was, is)
}

func open(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func TestRequestedReplacement(t *testing.T) {
	f := newFleet(t, "a")
	one, two := at("a", "one", `"1"`, ""), at("a", "two", `"2"`, triggeredBy("file.one"))
	f.apply(f.expect([]string{"file.one: create", "file.two: create"}, nil, one, two))
	before := open(t, f.roots["a"]+"/one")
	f.replaced = []string{"file.one"}
	plan := f.expect([]string{"file.one: replace", "file.two: replace"}, nil, one, two)
	f.wantShown(plan, "file.one on a: replace\n  deleted and made again, as -replace asks\n")
	// Nothing is kept of a plan that is not applied.
	if f.saved().Resources["file.one"].Tainted {
		t.Error("the state has a mark, want none")
	}
	f.replaced = nil
	saved, err := plan.Save(f.configuration, "", nil)
	f.check(err)
	if !strings.Contains(string(saved.JSON), `"replace_reason":"requested"`) || !strings.Contains(string(saved.JSON), `"replace":["file.one"]`) {
		t.Errorf("got %s, want the reason", saved.JSON)
	}
	if err := saved.Check(f.expect(nil, nil, one, two)); err == nil || !strings.Contains(err.Error(), "same options") {
		t.Errorf("got %v, want the saved plan refused", err)
	}
	f.replaced = []string{"file.one"}
	plan = f.expect([]string{"file.one: replace", "file.two: replace"}, nil, one, two)
	f.check(saved.Check(plan))
	f.apply(plan)
	if sameFile(t, f.roots["a"]+"/one", before) {
		t.Error("got the same file, want another one")
	}
	f.replaced = nil
	f.expect(nil, nil, one, two)

	// What does not exist yet is made.
	f.replaced = []string{"file.three"}
	f.expect([]string{"file.three: create"}, nil, one, two, at("a", "three", `"3"`, ""))
}

func TestReplacementIsRefused(t *testing.T) {
	f := newFleet(t, "a", "b")
	one := at("a", "one", `"1"`, "")
	many := "resource \"file\" \"many\" {\n  for_each = toset([\"x\", \"y\"])\n  host = host.a\n  path = \"/${each.key}\"\n  content = \"m\"\n}\n"
	directory := "resource \"directory\" \"d\" {\n  host = host.b\n  path = \"/d\"\n}\n"
	f.check(os.Mkdir(f.roots["b"]+"/d", 0o755))
	f.apply(f.expect([]string{"directory.d: adopt", `file.many["x"]: create`, `file.many["y"]: create`, "file.one: create"}, nil, one, many, directory))
	refuses := func(want, address string, blocks ...string) {
		t.Helper()
		f.replaced = []string{address}
		f.refuses(want, blocks...)
	}
	refuses("there is no file.none in the configuration nor in the state", "file.none", one, many, directory)
	refuses(`file.many has several instances, choose one: file.many["x"], file.many["y"]`, "file.many", one, many, directory)
	refuses("file.one is no longer declared", "file.one", many, directory)
	refuses("its object was there before it was managed, or nothing tells how to undo it: it cannot be deleted to be made again. To keep it: no -replace=directory.d", "directory.d", one, many, directory)
	refuses("would be deleted and made again, as -replace asks, and its lifecycle has prevent_destroy", "file.one", at("a", "one", `"1"`, "lifecycle { prevent_destroy = true }"), many, directory)
	f.choice = only("b")
	refuses("file.one is to be replaced and is left out by -host=b", "file.one", one, many, directory)
	f.has("a/one", "a/x", "a/y", "b/d")
}

func TestRequestedReplacementOfAnObject(t *testing.T) {
	o := newObjects(t)
	a, b := thing("a", "name = \"a\""), thing("b", "name = \"b\"\n"+first)
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, a, b))
	before := open(t, providertest.Path(o.dir, "a"))
	o.replaced = []string{"test_thing.b"}
	o.shows(o.expect([]string{"test_thing.b: replace", "test_thing.b (former object): delete"}, a, b), "is deleted, as -replace asks")
	o.replaced = []string{"test_thing.a"}
	plan := o.expect([]string{"test_thing.a: replace"}, a, b)
	o.shows(plan, "test_thing.a: replace\n  deleted and made again, as -replace asks\n")
	o.apply(plan)
	if sameFile(t, providertest.Path(o.dir, "a"), before) {
		t.Error("got the same object, want another one")
	}
	o.replaced = nil
	o.expect(nil, a, b)
}

func TestCheckReplaced(t *testing.T) {
	for address, want := range map[string]string{
		"file.a": "", `module.m["x"].file.a[0]`: "", "module.m": "is a module", "action.command.x": "tofa run action.command.x",
		"module.m.action.command.x": "tofa run", "file": "is not the address", "": "is not the address",
	} {
		if err := CheckReplaced(address); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", address, err, want)
		}
	}
}
