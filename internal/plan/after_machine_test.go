// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
)

// served declares a file of the machine that holds an object where the provider finds it.
func (o *objects) served(address, name, id, more string) string {
	content := fmt.Sprintf(`{"name":%q,"size":1,"id":%q,"secret":"s","rule":[]}`, name, id)
	return fmt.Sprintf("resource \"file\" %q {\n  host = host.me\n  path = %q\n  content = %q\n  %s\n}", address, providertest.Path(o.dir, name), content, more)
}

func TestDataAfterAMachine(t *testing.T) {
	for name, tt := range map[string]struct {
		source string
		more   []string
	}{
		"depends_on": {data("name = \"there\"\ndepends_on = [file.there]"), nil},
		"reference":  {data(`name = replace(replace(file.there.path, "DIR/", ""), ".json", "")`), nil},
		"local":      {data("name = local.name"), []string{"locals {\n  path = file.there.path\n  name = replace(replace(local.path, \"DIR/\", \"\"), \".json\", \"\")\n}"}},
		"action":     {data("name = \"there\"\ndepends_on = [action.command.a]"), []string{"action \"command\" \"a\" {\n  host = host.me\n  command = \"true\"\n  triggered_by = [file.there]\n}"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := newObjects(t)
			blocks := func(id string) []string {
				source, more := strings.ReplaceAll(tt.source, "DIR", o.dir), strings.ReplaceAll(strings.Join(tt.more, "\n"), "DIR", o.dir)
				return []string{more, o.served("there", "there", id, ""), source, o.secret("data.test_thing.a.id"), "output \"id\" { value = data.test_thing.a.id }"}
			}
			run := func(want ...string) []string {
				if name == "action" {
					return append(want[:1:1], append([]string{"action.command.a: run"}, want[1:]...)...)
				}
				return want
			}
			plan := o.expect(run("file.there: create", "file.s: create"), blocks("first")...)
			o.shows(plan, "content: (known after apply)", "id: (known after apply)")
			o.apply(plan)
			o.content("first")
			if got := string(plan.Outputs()["id"].Value); got != `"first"` {
				t.Errorf("output: got %s", got)
			}
			// Nothing changes: the plan reads it, and is empty.
			if plan := o.expect(nil, blocks("first")...); !plan.Empty() {
				t.Error("the plan is not empty")
			}
			// The former value is there, and must not be the one that counts.
			o.apply(o.expect(run("file.there: update", "file.s: update"), blocks("second")...))
			o.content("second")
			o.expect(nil, blocks("second")...)
			// A drift of the machine is a change too.
			o.made("there", "drifted")
			o.apply(o.expect(run("file.there: update", "file.s: update"), blocks("second")...))
			o.content("second")
		})
	}
}

// What the plan reads is compared with the machine, as without the dependency.
func TestDataReadByThePlanAfterAMachine(t *testing.T) {
	o := newObjects(t)
	o.made("there", "first")
	other := func(content string) string {
		return strings.ReplaceAll(strings.Replace(o.secret(`"`+content+`"`), `"s"`, `"other"`, 1), o.path("s"), o.path("other"))
	}
	source := data("name = \"there\"\ndepends_on = [file.other]")
	blocks := []string{other("1"), source, o.secret("data.test_thing.a.id"), thing("b", "count = data.test_thing.a.size\nname = \"b\"")}
	if _, diags := o.planned(New, false, blocks...); !diags.HasErrors() || !strings.Contains(diags.Error(), "Unknown number of instances") {
		t.Errorf("got %v, want an unknown count", diags)
	}
	o.apply(o.expect([]string{"file.other: create"}, blocks[0]))
	// A count needs its value: it was read.
	o.apply(o.expect([]string{"file.s: create", "test_thing.b[0]: create"}, blocks...))
	o.made("there", "second")
	o.shows(o.expect([]string{"file.s: update"}, blocks...), "second")
}

// A file that waits for a data source is compared once it was read: the next source
// then knows whether the file changes.
func TestDataAfterAnotherOne(t *testing.T) {
	o := newObjects(t)
	blocks := func(id string) []string {
		return []string{
			o.served("a", "a", id, ""), data("name = \"a\"\ndepends_on = [file.a]"),
			strings.Replace(o.served("b", "b", "ID", ""), "ID", "${data.test_thing.a.id}", 1),
			"data \"test_thing\" \"b\" {\n  name = \"b\"\n  depends_on = [file.b]\n}",
			o.secret("data.test_thing.b.id"),
		}
	}
	o.apply(o.expect([]string{"file.a: create", "file.b: create", "file.s: create"}, blocks("first")...))
	o.content("first")
	o.expect(nil, blocks("first")...)
	o.apply(o.expect([]string{"file.a: update", "file.b: update", "file.s: update"}, blocks("second")...))
	o.content("second")
	o.expect(nil, blocks("second")...)
}

// The configuration of a provider can come from a machine, even when the provider
// already has objects.
func TestProviderConfiguredAfterAMachine(t *testing.T) {
	o := newObjects(t)
	providertest.LinkAs(t, o.configuration, "other")
	o.made("there", o.dir)
	other := strings.ReplaceAll(strings.Replace(o.secret(`"1"`), `"s"`, `"other"`, 1), o.path("s"), o.path("other"))
	blocks := []string{
		"providers {\n  other = { source = \"./terraform-provider-other\" }\n}", other,
		data("name = \"there\"\ndepends_on = [file.other]"),
		"provider \"other\" { dir = data.test_thing.a.id }",
		"resource \"other_thing\" \"b\" { name = \"b\" }",
	}
	o.apply(o.expect([]string{"file.other: create", "other_thing.b: create"}, blocks...))
	o.expect(nil, blocks...)
	blocks[1] = strings.Replace(other, `"1"`, `"2"`, 1)
	if _, diags := o.planned(New, false, blocks...); !diags.HasErrors() || !strings.Contains(diags.Error(), `The configuration of the provider "other" depends on`) {
		t.Errorf("got %v, want an unknown configuration", diags)
	}
}

// A resource that another change replaces changes too.
func TestDataAfterAReplacedFile(t *testing.T) {
	o := newObjects(t)
	trigger := func(content string) string {
		return strings.ReplaceAll(strings.Replace(o.secret(`"`+content+`"`), `"s"`, `"trigger"`, 1), o.path("s"), o.path("trigger"))
	}
	blocks := func(content string) []string {
		return []string{
			trigger(content), o.served("there", "there", "first", "lifecycle { replace_triggered_by = [file.trigger] }"),
			data("name = \"there\"\ndepends_on = [file.there]"), o.secret("data.test_thing.a.id"),
		}
	}
	o.apply(o.expect([]string{"file.trigger: create", "file.there: create", "file.s: create"}, blocks("1")...))
	o.expect(nil, blocks("1")...)
	plan := o.expect([]string{"file.trigger: update", "file.there: replace", "file.s: update"}, blocks("2")...)
	o.apply(plan)
	o.content("first")
}

// A tainted resource is made again, although its declaration did not change.
func TestDataAfterATaintedFile(t *testing.T) {
	o := newObjects(t)
	blocks := []string{o.served("there", "there", "first", ""), data("name = \"there\"\ndepends_on = [file.there]"), o.secret("data.test_thing.a.id")}
	o.apply(o.expect([]string{"file.there: create", "file.s: create"}, blocks...))
	o.change(func(saved *state.State) { saved.Resources["file.there"].Tainted = true })
	// Only the state changes: the source has nothing to wait for.
	o.refreshes(nil, blocks...)
	plan := o.expect([]string{"file.there: replace", "file.s: update"}, blocks...)
	o.shows(plan, "content: (known after apply)")
	o.apply(plan)
	o.content("first")
	o.expect(nil, blocks...)
}

// A failure on the machine leaves the data source unread, and what uses it as it was.
func TestDataAfterAFailure(t *testing.T) {
	o := newObjects(t)
	blocks := func(command string) []string {
		return []string{
			"resource \"file\" \"t\" {\n  host = host.me\n  path = \"" + o.path("t") + "\"\n  content = \"1\"\n}",
			"action \"command\" \"a\" {\n  host = host.me\n  command = \"" + command + "\"\n  triggered_by = [file.t]\n}",
			data("name = \"there\"\ndepends_on = [action.command.a]"), o.secret("data.test_thing.a.id"),
		}
	}
	o.made("there", "first")
	plan := o.expect([]string{"file.t: create", "action.command.a: run", "file.s: create"}, blocks("exit 1")...)
	if err := o.try(plan); err == nil {
		t.Fatal("the action must fail")
	}
	if _, err := os.Stat(o.path("s")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no file", err)
	}
	// Only the action is left to do: the source waits for it.
	plan = o.expect([]string{"action.command.a: run", "file.s: create"}, blocks("true")...)
	o.shows(plan, "content: (known after apply)")
	o.apply(plan)
	o.content("first")
	o.expect(nil, blocks("true")...)
}
