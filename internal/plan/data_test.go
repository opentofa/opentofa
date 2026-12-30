// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func data(arguments string) string {
	return "data \"test_thing\" \"a\" {\n" + arguments + "\n}"
}

// made puts an object where the provider finds it, out of any state.
func (o *objects) made(name, id string) {
	o.Helper()
	text := `{"name":"` + name + `","size":1,"id":"` + id + `","secret":"secret of ` + name + `","rule":[]}`
	o.check(os.WriteFile(providertest.Path(o.dir, name), []byte(text), 0o600))
}

func TestDataReadByThePlan(t *testing.T) {
	o := newObjects(t)
	o.made("there", "first")
	blocks := []string{data(`name = "there"`), o.secret("data.test_thing.a.id"), thing("b", "count = data.test_thing.a.size\nname = \"b\"")}
	o.apply(o.expect([]string{"file.s: create", "test_thing.b[0]: create"}, blocks...))
	o.content("first")
	o.expect(nil, blocks...)

	// What it gives now is compared with what the machine has.
	o.made("there", "second")
	o.apply(o.expect([]string{"file.s: update"}, blocks...))
	o.content("second")

	plan, diags := o.planned(New, false, data(`name = "none"`))
	if !diags.HasErrors() || !strings.Contains(diags.Error(), "No object has this name.") {
		t.Errorf("got %v and %v", plan, diags)
	}
	text := o.shows(o.expect([]string{"file.s: update"}, blocks[0], o.secret("data.test_thing.a.secret"), "resource \"test_thing\" \"b\" {\n  count = 1\n  name = \"b\"\n}"), "it is sensitive and is not shown")
	if strings.Contains(text, "secret of") {
		t.Errorf("the secret is shown:\n%s", text)
	}
}

func TestDataReadByTheApply(t *testing.T) {
	for name, source := range map[string]string{
		"its argument is not known":   data(`name = replace(test_thing.a.id, "id of ", "")`),
		"it comes after what is made": data("name = \"a\"\ndepends_on = [test_thing.a]"),
		"both":                        data("name = replace(test_thing.a.id, \"id of \", \"\")\ndepends_on = [test_thing.a]"),
	} {
		t.Run(name, func(t *testing.T) {
			o := newObjects(t)
			blocks := func(size string) []string {
				return []string{thing("a", "name = \"a\"\nsize = "+size), source, o.secret("\"size ${data.test_thing.a.size}\""), "output \"size\" { value = data.test_thing.a.size }"}
			}
			plan := o.expect([]string{"test_thing.a: create", "file.s: create"}, blocks("1")...)
			o.shows(plan, "content: (known after apply)", "size: (known after apply)")
			o.apply(plan)
			o.content("size 1")
			if got := string(plan.Outputs()["size"].Value); got != "1" {
				t.Errorf("output: got %s", got)
			}
			o.expect(nil, blocks("1")...)
		})
	}
	// The change of what it comes after may change what it gives.
	o := newObjects(t)
	blocks := func(size string) []string {
		return []string{thing("a", "name = \"a\"\nsize = "+size), data("name = \"a\"\ndepends_on = [test_thing.a]"), o.secret("\"size ${data.test_thing.a.size}\"")}
	}
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, blocks("1")...))
	o.apply(o.expect([]string{"test_thing.a: update", "file.s: update"}, blocks("2")...))
	o.content("size 2")
	o.expect(nil, blocks("2")...)
}

// The configuration is evaluated for a file before a changes, and a changes to what was
// announced: the data source is still read after it.
func TestDataReadAfterAnotherValue(t *testing.T) {
	o := newObjects(t)
	a := func(size, more string) string { return thing("a", "name = \"a\"\nsize = "+size+more) }
	source := data("name = \"a\"\ndepends_on = [test_thing.a]")
	file := o.secret("\"size ${data.test_thing.a.size}\"")
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, a("1", ""), source, file))
	first := strings.ReplaceAll(strings.Replace(o.secret("test_thing.x.id"), `"s"`, `"first"`, 1), o.path("s"), o.path("first"))
	blocks := []string{thing("x", `name = "x"`), first, a("2", "\ndepends_on = [file.first]"), source, file}
	o.apply(o.expect([]string{"test_thing.x: create", "file.first: create", "test_thing.a: update", "file.s: update"}, blocks...))
	o.content("size 2")
	o.expect(nil, blocks...)
}

// An object that is gone does not prevent what it was used for from being
// deleted.
func TestDestroyWithoutTheData(t *testing.T) {
	o := newObjects(t)
	o.made("there", "first")
	blocks := []string{data(`name = "there"`), o.secret("data.test_thing.a.id"), thing("b", `name = "b"`)}
	o.apply(o.expect([]string{"file.s: create", "test_thing.b: create"}, blocks...))
	o.check(os.Remove(providertest.Path(o.dir, "there")))
	plan, diags := o.planned(Destroy, true, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.same(plan, []string{"test_thing.b: delete", "file.s: delete"})
	o.apply(plan)
}
