// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// objects is a lab whose configuration has the provider of the tests.
type objects struct {
	*lab
	dir string
	// agents are those that are sent to the machines, and said what the engine
	// tells about it.
	agents fs.FS
	said   strings.Builder
	// limit is the number of operations at the same time, 0 for the usual ones.
	limit int
	// tolerant has the engine set aside the machines that cannot be reached, but those
	// that are away, which are known, if there are some.
	tolerant bool
	away     []Away
	choice   *Choice
	replaced []string
	// fromState reads nothing of what is managed.
	fromState bool
}

func newObjects(t *testing.T) *objects {
	l := newLab(t)
	providertest.Link(t, l.configuration)
	return &objects{lab: l, dir: t.TempDir()}
}

// planned plans the blocks with a planner; the plan stops its providers.
func (o *objects) planned(planner func(*config.Config, *state.Store, Connect) (*Plan, hcl.Diagnostics), recall bool, blocks ...string) (*Plan, hcl.Diagnostics) {
	o.Helper()
	text := "host \"me\" { connection = \"local\" }\nproviders {\n  test = { source = \"./terraform-provider-test\" }\n}\n" + strings.Join(blocks, "\n")
	if !strings.Contains(text, "provider \"test\"") {
		text += "\nprovider \"test\" { dir = \"" + o.dir + "\" }\n"
	}
	o.check(os.WriteFile(filepath.Join(o.configuration, "main.hcl"), []byte(text), 0o600))
	saved, err := o.store.Read()
	o.check(err)
	engine := NewEngine(o.Context(), nil)
	if recall {
		engine.Recall(saved)
	} else {
		engine.Compare(saved)
	}
	engine.Limit(o.limit)
	connector := transport.Connector{Agents: o.agents}
	engine.OpenTunnels(connector.Tunnel)
	engine.SendProviders(connector.Send, &o.said)
	if o.tolerant {
		engine.SetAside(o.away)
	}
	engine.Choose(o.choice, false)
	engine.Replace(o.replaced)
	engine.FromState(o.fromState)
	configuration, diags := engine.Load(func() (*config.Config, hcl.Diagnostics) { return config.Load(o.configuration, nil, engine) })
	if diags.HasErrors() {
		engine.Close()
		return nil, diags
	}
	plan, diags := planner(configuration, o.store, o.connect)
	if diags.HasErrors() {
		engine.Close()
		return nil, diags
	}
	o.Cleanup(func() { o.check(plan.Close()) })
	return plan, diags
}

// bare plans a configuration without any provider.
func (o *objects) bare() (*Plan, hcl.Diagnostics) {
	o.check(os.WriteFile(filepath.Join(o.configuration, "main.hcl"), []byte("host \"me\" { connection = \"local\" }\n"), 0o600))
	saved, err := o.store.Read()
	o.check(err)
	engine := NewEngine(o.Context(), nil)
	defer engine.Close()
	engine.Compare(saved)
	configuration, diags := config.Load(o.configuration, nil, engine)
	if diags.HasErrors() {
		o.Fatal(diags)
	}
	return New(configuration, o.store, o.connect)
}

// expect plans the blocks and checks the changes, as "address: action".
func (o *objects) expect(want []string, blocks ...string) *Plan {
	o.Helper()
	plan, diags := o.planned(New, false, blocks...)
	if diags.HasErrors() {
		o.Fatal(diags)
	}
	o.same(plan, want)
	return plan
}

func (o *objects) same(plan *Plan, want []string) {
	o.Helper()
	var got []string
	for _, change := range plan.Changes {
		if change.Action != None {
			got = append(got, change.Address+": "+string(change.Action))
		}
	}
	if !slices.Equal(got, want) {
		o.Fatalf("got %q, want %q", got, want)
	}
}

func (o *objects) shows(plan *Plan, want ...string) string {
	o.Helper()
	var text strings.Builder
	o.check(plan.Show(&text))
	for _, one := range want {
		if !strings.Contains(text.String(), one) {
			o.Errorf("no %q in:\n%s", one, text.String())
		}
	}
	return text.String()
}

func thing(name, arguments string) string {
	return "resource \"test_thing\" \"" + name + "\" {\n" + arguments + "\n}"
}

func (o *objects) secret(value string) string {
	return "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + o.path("s") + "\"\n  content = " + value + "\n}"
}

func (o *objects) content(want string) {
	o.Helper()
	got, err := os.ReadFile(o.path("s"))
	o.check(err)
	if string(got) != want {
		o.Errorf("got %q, want %q", got, want)
	}
}

func TestLifeOfAnObject(t *testing.T) {
	o := newObjects(t)
	plan := o.expect([]string{"test_thing.a: create"}, thing("a", "name = \"a\"\nsize = 1"))
	if text := o.shows(plan, "id: (known after apply)", "secret: (sensitive)", "size: 1"); strings.Contains(text, " on ") {
		t.Errorf("an object is on no machine:\n%s", text)
	}
	o.apply(plan)
	o.expect(nil, thing("a", "name = \"a\"\nsize = 1"))

	plan = o.expect([]string{"test_thing.a: update"}, thing("a", "name = \"a\"\nsize = 2"))
	o.shows(plan, "size: 1 -> 2")
	o.apply(plan)

	plan = o.expect([]string{"test_thing.a: replace"}, thing("a", "name = \"b\"\nsize = 2"))
	o.shows(plan, "for the change of: name", "name: a -> b")
	o.apply(plan)
	if _, err := os.Stat(providertest.Path(o.dir, "a")); !os.IsNotExist(err) {
		t.Errorf("the former object is still there: %v", err)
	}

	// Outside of tofa, it changes and then disappears.
	path := providertest.Path(o.dir, "b")
	text, err := os.ReadFile(path)
	o.check(err)
	o.check(os.WriteFile(path, []byte(strings.Replace(string(text), `"size":2`, `"size":7`, 1)), 0o600))
	plan = o.expect([]string{"test_thing.a: update"}, thing("a", "name = \"b\"\nsize = 2"))
	o.shows(plan, "drift: changed outside of tofa", "size: 2 -> 7", "size: 7 -> 2")
	o.check(os.Remove(path))
	plan = o.expect([]string{"test_thing.a: create"}, thing("a", "name = \"b\"\nsize = 2"))
	o.shows(plan, "drift: deleted outside of tofa")
	o.apply(plan)

	plan = o.expect([]string{"test_thing.a: delete"})
	o.shows(plan, "will be deleted: id of b")
	o.apply(plan)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the object is still there: %v", err)
	}
	o.expect(nil)
}

func TestValueKnownAfterApply(t *testing.T) {
	o := newObjects(t)
	output := "output \"id\" { value = test_thing.a.id }"
	blocks := func(name string) []string {
		return []string{thing("a", "name = \""+name+"\""), o.secret("test_thing.a.secret"), thing("b", "name = \"after ${test_thing.a.id}\""), output}
	}
	plan := o.expect([]string{"test_thing.a: create", "file.s: create", "test_thing.b: create"}, blocks("a")...)
	if text := o.shows(plan, "content: (sensitive)", "name: (known after apply)", "id: (known after apply)"); strings.Contains(text, "secret of") {
		t.Errorf("the secret is shown:\n%s", text)
	}
	o.apply(plan)
	o.content("secret of a")
	if got := string(plan.Outputs()["id"].Value); got != `"id of a"` {
		t.Errorf("output: got %s", got)
	}
	if _, err := os.Stat(providertest.Path(o.dir, "after id of a")); err != nil {
		t.Error(err)
	}
	o.expect(nil, blocks("a")...)

	o.apply(o.expect([]string{"test_thing.a: replace", "file.s: update", "test_thing.b: replace"}, blocks("c")...))
	o.content("secret of c")
	o.expect(nil, blocks("c")...)
}

func TestAnnouncedChangeThatIsNotNeeded(t *testing.T) {
	o := newObjects(t)
	count := func(size string) []string {
		return []string{thing("a", "name = \"a\"\nsize = "+size+"\nrule { port = "+size+" }"), o.secret("\"${test_thing.a.rule[0].label != \"\"}\"")}
	}
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, count("1")...))
	o.content("true")
	o.expect(nil, count("1")...)
}

func TestObjectOutsideOfThePlan(t *testing.T) {
	t.Run("file that exists", func(t *testing.T) {
		o := newObjects(t)
		o.check(os.WriteFile(o.path("s"), []byte("mine"), 0o600))
		plan := o.expect([]string{"test_thing.a: create", "file.s: update"}, thing("a", `name = "a"`), o.secret("test_thing.a.id"))
		o.shows(plan, "already exists: it will be overwritten")
	})
	t.Run("file changed since the plan", func(t *testing.T) {
		o := newObjects(t)
		o.check(os.WriteFile(o.path("s"), []byte("mine"), 0o600))
		// The dependency does not change the machine that the file is on.
		plan := o.expect([]string{"test_thing.a: create", "file.s: update"}, thing("a", `name = "a"`), o.secret("test_thing.a.id"))
		o.check(os.WriteFile(o.path("s"), []byte("other"), 0o600))
		if err := o.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
			t.Errorf("got %v", err)
		}
		o.content("other")
	})
	t.Run("path that is unknown", func(t *testing.T) {
		o := newObjects(t)
		file := "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + o.files + "/${replace(test_thing.a.id, \" \", \"\")}\"\n  content = \"new\"\n}"
		o.check(os.WriteFile(o.path("idofa"), []byte("mine"), 0o600))
		plan := o.expect([]string{"test_thing.a: create", "file.s: create"}, thing("a", `name = "a"`), file)
		o.shows(plan, "path: (known after apply)")
		if err := o.try(plan); err == nil || !strings.Contains(err.Error(), "already exists, which the plan could not tell") {
			t.Errorf("got %v", err)
		}
		got, err := os.ReadFile(o.path("idofa"))
		o.check(err)
		if string(got) != "mine" {
			t.Errorf("the file was overwritten: %q", got)
		}
	})
}

func TestFailedCreation(t *testing.T) {
	o := newObjects(t)
	for _, name := range []string{"refused", "half"} {
		unfinished := name == "half"
		plan := o.expect([]string{"test_thing." + name + ": create", "file.s: create"}, thing(name, `name = "`+name+`"`), o.secret("test_thing."+name+".id"))
		if err := o.try(plan); err == nil || !strings.Contains(err.Error(), "changes not made because of a failure: 1") {
			t.Errorf("%s: got %v", name, err)
		}
		saved, err := o.store.Read()
		o.check(err)
		kept := saved.Objects["test_thing."+name]
		if (kept != nil) != unfinished || unfinished && !kept.Unfinished {
			t.Errorf("%s: the state has %+v", name, kept)
		}
	}
	plan := o.expect([]string{"test_thing.half: replace"}, thing("half", `name = "half"`))
	o.shows(plan, "its creation failed: it is deleted and made again")
	o.apply(o.expect([]string{"test_thing.half: delete"}))
}

func TestActionAfterAnObject(t *testing.T) {
	o := newObjects(t)
	action := "action \"command\" \"note\" {\n  host = host.me\n  command = \"echo '${test_thing.a.id}' >> " + o.path("s") + "\"\n  triggered_by = [test_thing.a]\n}"
	blocks := func(size string) []string { return []string{thing("a", "name = \"a\"\nsize = "+size), action} }
	plan := o.expect([]string{"test_thing.a: create", "action.command.note: run"}, blocks("1")...)
	o.shows(plan, "command: (known after apply)")
	o.apply(plan)
	o.content("id of a\n")
	o.expect(nil, blocks("1")...)
	o.apply(o.expect([]string{"test_thing.a: update", "action.command.note: run"}, blocks("2")...))
	o.content("id of a\nid of a\n")

	plan, diags := o.planned(RunAction("action.command.note"), true, blocks("2")...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.apply(plan)
	o.content("id of a\nid of a\nid of a\n")
}

func TestActionAfterTheRemovalOfAnObject(t *testing.T) {
	o := newObjects(t)
	o.apply(o.expect([]string{"test_thing.a: create", "action.command.note: run"}, thing("a", `name = "a"`),
		"action \"command\" \"note\" {\n  host = host.me\n  command = \"echo '${test_thing.a.id}' >> "+o.path("s")+"\"\n  on_delete = true\n  triggered_by = [test_thing.a]\n}"))
	o.apply(o.expect([]string{"test_thing.a: delete", "action.command.note: run"}))
	o.content("id of a\nid of a\n")
}

func TestDestroyObjects(t *testing.T) {
	o := newObjects(t)
	blocks := []string{thing("a", `name = "a"`), thing("b", `name = "${test_thing.a.id}"`), o.secret("test_thing.b.id")}
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create", "file.s: create"}, blocks...))
	plan, diags := o.planned(Destroy, true, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.same(plan, []string{"file.s: delete", "test_thing.b: delete", "test_thing.a: delete"})
	o.apply(plan)
	left, err := os.ReadDir(o.dir)
	o.check(err)
	if len(left) > 0 {
		t.Errorf("still there: %v", left)
	}
}

// The provider is configured with what another change gives.
func TestProviderConfiguredDuringTheApply(t *testing.T) {
	o := newObjects(t)
	blocks := []string{
		"providers {\n  other = { source = \"./terraform-provider-other\" }\n}",
		"provider \"test\" { dir = \"" + o.dir + "\" }",
		"provider \"other\" { dir = replace(test_thing.a.id, \"id of a\", \"" + o.dir + "\") }",
		thing("a", `name = "a"`),
	}
	o.check(os.Symlink(providertest.Program(t), filepath.Join(o.configuration, "terraform-provider-other")))
	plan := o.expect([]string{"test_thing.a: create"}, blocks...)
	o.apply(plan)
	o.expect(nil, blocks...)
}

func TestWavesWithObjects(t *testing.T) {
	o := newObjects(t)
	o.remote("a")
	o.remote("b")
	content := func(host string) string {
		return strings.Replace(on(host, ""), "content = ", "content = \"${test_thing."+host+".id}\" != \"\" ? \"x\" : ", 1)
	}
	plan := o.expect([]string{"test_thing.a: create", "file.a: create", "test_thing.b: create", "file.b: create"},
		thing("a", `name = "a"`), content("a"), thing("b", `name = "b"`), content("b"))
	if got := len(plan.Waves(1)); got != 2 {
		t.Errorf("got %d waves, want one for each machine", got)
	}
	plan.WaveSize = 1
	o.apply(plan)
}

func TestObjectErrors(t *testing.T) {
	tests := []struct {
		name, want string
		blocks     []string
	}{
		{"number of instances", "only known after the changes", []string{thing("a", `name = "a"`), thing("b", "count = test_thing.a.id == \"x\" ? 1 : 0\nname = \"b\"")}},
		{"variable without a value", "Give one with -var", []string{"variable \"unset\" {}", thing("a", `name = "a"`), "resource \"file\" \"s\" {\n  host = host.me\n  path = \"/a\"\n  content = var.unset\n}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newObjects(t)
			_, diags := o.planned(New, false, tt.blocks...)
			if !diags.HasErrors() || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %v, want %q", diags, tt.want)
			}
		})
	}
	t.Run("provider that is gone", func(t *testing.T) {
		o := newObjects(t)
		o.apply(o.expect([]string{"test_thing.a: create"}, thing("a", `name = "a"`)))
		_, diags := o.bare()
		if !diags.HasErrors() || !strings.Contains(diags.Error(), "is no longer in the configuration") {
			t.Errorf("got %v", diags)
		}
	})
}

func TestShowDifferenceOfTexts(t *testing.T) {
	lines := cty.StringVal("one\ntwo\n")
	for name, tt := range map[string]struct {
		after cty.Value
		want  string
	}{
		"later": {cty.UnknownVal(cty.String), "  a: (8 bytes) -> (known after apply)\n"},
		"known": {cty.StringVal("one\nthree\n"), "    -two\n    +three\n"},
	} {
		var text strings.Builder
		(&object{}).showDifference(&text, false, "", cty.ObjectVal(map[string]cty.Value{"a": lines}), cty.ObjectVal(map[string]cty.Value{"a": tt.after}))
		if !strings.Contains(text.String(), tt.want) {
			t.Errorf("%s: got %q, want %q", name, text.String(), tt.want)
		}
	}
}

func TestConforms(t *testing.T) {
	object := func(id, name cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": id, "names": cty.ListVal([]cty.Value{name})})
	}
	a, b, unknown := cty.StringVal("a"), cty.StringVal("b"), cty.UnknownVal(cty.String)
	for name, tt := range map[string]struct {
		value, planned cty.Value
		want           bool
	}{
		"unknown part": {object(a, b), object(unknown, b), true},
		"other value":  {object(a, a), object(unknown, b), false},
		"null":         {cty.NullVal(object(a, b).Type()), object(unknown, b), false},
		"other length": {cty.ListVal([]cty.Value{a, a}), cty.ListVal([]cty.Value{unknown}), false},
		"nested":       {object(a, b), object(a, unknown), true},
	} {
		if got := conforms(tt.value, tt.planned); got != tt.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// TestCompareDuringTheApply compares an object again while others are written in the state.
func TestCompareDuringTheApply(t *testing.T) {
	o := newObjects(t)
	blocks := []string{thing("many", "count = 8\nname = \"m${count.index}\"")}
	for _, name := range []string{"a", "b", "c", "d"} {
		blocks = append(blocks, thing(name, "name = \""+name+"\""), thing(name+"_next", "name = \"next ${test_thing."+name+".id}\""))
	}
	plan, diags := o.planned(New, false, blocks...)
	if diags.HasErrors() || len(plan.Changes) != 16 {
		t.Fatal(diags)
	}
	o.apply(plan)
	o.expect(nil, blocks...)
}
