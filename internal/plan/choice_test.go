// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

func only(hosts ...string) *Choice { return &Choice{Hosts: hosts} }

func labelled(name string, values ...string) *Choice {
	return &Choice{Labels: map[string][]string{name: values}}
}

// contacted checks which machines the last plan tried.
func (f *fleet) contacted(want ...string) {
	f.Helper()
	if got := slices.Sorted(maps.Keys(f.asked)); !slices.Equal(got, want) {
		f.Errorf("got the machines %q contacted, want %q", got, want)
	}
}

func (f *fleet) refuses(want string, blocks ...string) {
	f.Helper()
	plan, diags := f.planned(New, nil, blocks...)
	if plan != nil {
		f.Fatalf("got a plan, want %q", want)
	}
	wantDetail(f.T, diags, want)
}

func TestPicks(t *testing.T) {
	host := func(name string, labels map[string]cty.Value) *config.Host {
		value := cty.MapValEmpty(cty.String)
		if len(labels) > 0 {
			value = cty.MapVal(labels)
		}
		return &config.Host{Name: name, Value: cty.ObjectVal(map[string]cty.Value{"labels": value})}
	}
	web := host(`web["a"]`, map[string]cty.Value{"role": cty.StringVal("web"), "site": cty.StringVal("paris")})
	vague := host("vague", map[string]cty.Value{"role": cty.StringVal("web"), "site": cty.UnknownVal(cty.String)})
	for _, tt := range []struct {
		name          string
		choice        *Choice
		host          *config.Host
		picked, known bool
	}{
		{"no choice", nil, web, true, true},
		{"block", only("web"), web, true, true},
		{"instance", only(`web["a"]`), web, true, true},
		{"other instance", only(`web["b"]`), web, false, true},
		{"start of a name", only("we"), web, false, true},
		{"one of two names", only("db", "web"), web, true, true},
		{"label", labelled("role", "web"), web, true, true},
		{"one of two values", labelled("role", "db", "web"), web, true, true},
		{"other value", labelled("role", "db"), web, false, true},
		{"other label", labelled("rack", "web"), web, false, true},
		{"two labels", &Choice{Labels: map[string][]string{"role": {"web"}, "site": {"paris"}}}, web, true, true},
		{"one label of two", &Choice{Labels: map[string][]string{"role": {"web"}, "site": {"rome"}}}, web, false, true},
		{"name and label", &Choice{Hosts: []string{"web"}, Labels: map[string][]string{"role": {"web"}}}, web, true, true},
		{"name without the label", &Choice{Hosts: []string{"web"}, Labels: map[string][]string{"role": {"db"}}}, web, false, true},
		{"unknown value", labelled("site", "paris"), vague, false, false},
		{"unknown value of another label", labelled("role", "web"), vague, true, true},
		{"unknown value that does not matter", &Choice{Labels: map[string][]string{"role": {"db"}, "site": {"paris"}}}, vague, false, true},
	} {
		if picked, known := tt.choice.Picks(tt.host); picked != tt.picked || known != tt.known {
			t.Errorf("%s: got %t, known: %t", tt.name, picked, known)
		}
	}
}

func TestChosenMachines(t *testing.T) {
	f := newFleet(t, "a", "b", "c")
	f.labels = map[string]string{"a": `role = "web"`, "b": `role = "web"`, "c": `role = "db"`}
	blocks := []string{at("a", "one", `"1"`, ""), at("b", "two", `"2"`, ""), at("c", "three", `"3"`, ""),
		"output \"three\" { value = file.three.path }\n", "output \"role\" { value = host.c.labels.role }\n"}
	f.choice = labelled("role", "web")
	// The other machine is off, and it does not matter.
	f.on("a", "b")
	plan := f.expect([]string{"file.one: create", "file.two: create"}, nil, blocks...)
	f.contacted("a", "b")
	f.wantShown(plan, "Plan: 2 to create.\nLeft out by -label role=web: hosts: 2, resources and actions: 1.\n")
	if len(plan.Away()) > 0 {
		t.Errorf("got %v", plan.Away())
	}
	text, err := plan.Describe()
	f.check(err)
	var shown description
	f.check(json.Unmarshal(text, &shown))
	if !slices.Equal(shown.LeftOut, []string{"file.three"}) || !reflect.DeepEqual(shown.Choice, f.choice) {
		t.Errorf("got %v and %v", shown.LeftOut, shown.Choice)
	}
	f.apply(plan)
	f.has("a/one", "b/two")
	if saved := f.saved(); len(saved.Resources) != 2 || saved.Outputs["three"] != nil || saved.Outputs["role"] == nil {
		t.Errorf("got %v and %v", saved.Resources, saved.Outputs)
	}
	f.wantShown(f.expect(nil, nil, blocks...), "No changes: the chosen machines match the configuration.\n")

	// Another label of a machine is not a change.
	f.on("a", "b", "c")
	f.choice = nil
	f.apply(f.expect([]string{"file.three: create"}, nil, blocks...))
	f.labels["a"] = `role = "other"`
	f.expect(nil, nil, blocks...)
	f.contacted("a", "b", "c")

	// Nothing else is removed, nor refreshed.
	for _, planner := range []Options{{RefreshOnly: true}, {Destroy: true}} {
		f.choice = only("b")
		plan, diags := f.planned(planner.Plan, nil, blocks...)
		want := []string{"file.two: delete"}
		if planner.RefreshOnly {
			want = nil
		}
		f.same(plan, diags, want, nil)
		f.contacted("b")
		f.apply(plan)
	}
	f.has("a/one", "c/three")
	if saved := f.saved(); len(saved.Resources) != 2 || len(saved.Outputs) != 2 {
		t.Errorf("got %v and %v", saved.Resources, saved.Outputs)
	}
}

func TestChoiceOfNothing(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.labels = map[string]string{"a": `role = "web"`, "b": `role = "db"`}
	block := at("a", "one", `"1"`, "")
	for want, choice := range map[string]*Choice{
		"no host fits -host=x":                         only("a", "x"),
		"no host fits -label role=x":                   labelled("role", "web", "x"),
		"no host fits -host=x, -label site=paris":      {Hosts: []string{"x"}, Labels: map[string][]string{"site": {"paris"}}},
		"no host fits -host=a -label role=db together": {Hosts: []string{"a"}, Labels: map[string][]string{"role": {"db"}}},
	} {
		f.choice = choice
		f.refuses(want, block)
		f.contacted()
	}
}

// TestChosenNeedsWhatIsLeft uses the values of a machine that is left out: only those that
// the state has as they are declared.
func TestChosenNeedsWhatIsLeft(t *testing.T) {
	f := newFleet(t, "a", "b")
	base := func(content, more string) string { return at("b", "base", content, more) }
	user := at("a", "user", "file.base.content", "")
	action := "action \"command\" \"x\" {\n  host = host.a\n  command = \"true\"\n  triggered_by = [file.base]\n}\n"
	f.choice = only("a")
	const start = "file.user needs file.base, which is left out by -host=a and "
	f.refuses(start+"was never applied. Choose host.b too, with -host", base(`"1"`, ""), user)
	f.choice = nil
	f.apply(f.expect([]string{"file.base: create"}, nil, base(`"1"`, "")))
	f.choice = only("a")
	f.on("a")
	f.apply(f.expect([]string{"file.user: create"}, nil, base(`"1"`, ""), user, action))
	f.contacted("a")
	f.refuses(start+"has changes to make", base(`"2"`, ""), user)
	f.refuses(start+"has changes to make", base(`"1"`, `mode = "0600"`), user)
	f.contacted("a")
	// What does not need it goes on, and an action is not triggered.
	f.expect([]string{"file.user: delete"}, nil, base(`"2"`, ""), action)

	saved := f.saved()
	tainted := *saved.Resources["file.base"]
	tainted.Tainted = true
	saved.Resources["file.base"] = &tainted
	f.check(f.store.Write(saved))
	f.refuses(start+"is to be replaced", base(`"1"`, ""), user)
}

func TestRemovalNeededByWhatIsLeft(t *testing.T) {
	f := newFleet(t, "a", "b")
	base, user := at("a", "base", `"1"`, ""), at("b", "user", "file.base.path", "")
	f.apply(f.expect([]string{"file.base: create", "file.user: create"}, nil, base, user))
	f.choice = only("a")
	const want = "file.base cannot be removed before file.user on host.b, which needs it and is left out by -host=a"
	f.refuses(want)
	_, diags := f.planned(Destroy, nil, base, user)
	wantDetail(t, diags, want)
	f.contacted("a")
	// Another name for the same object removes nothing.
	f.apply(f.expect([]string{"file.other: rename"}, nil, strings.Replace(base, `"base"`, `"other"`, 1), strings.Replace(user, "file.base", "file.other", 1)))
	f.has("a/base", "b/user")
}

func TestMoveFromWhatIsLeft(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.apply(f.expect([]string{"file.x: create"}, nil, at("b", "x", `"1"`, "")))
	f.choice = only("a")
	f.refuses("file.x is still on host.b, which is left out by -host=a", at("a", "x", `"1"`, ""))
	// The other way round, it stays where it is.
	f.choice = only("b")
	f.expect(nil, nil, at("a", "x", `"1"`, ""))
	f.has("b/x")
}

func TestHostThatIsNoLongerDeclared(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.apply(f.expect([]string{"file.x: create", "file.y: create"}, nil, at("a", "x", `"1"`, ""), at("b", "y", `"1"`, "")))
	delete(f.roots, "b")
	f.choice = only("a")
	f.expect(nil, nil, at("a", "x", `"1"`, ""))
	f.contacted("a")
	f.choice = only("b")
	f.expect([]string{"file.y: delete"}, nil, at("a", "x", `"1"`, ""))
	f.contacted("b")
}

func TestFormerObjectNeededByWhatIsLeft(t *testing.T) {
	f := newFleet(t, "a", "b")
	base := func(path string) string {
		return strings.Replace(at("a", "base", `"1"`, "lifecycle { create_before_destroy = true }"), `"/base"`, `"/`+path+`"`, 1)
	}
	user := at("b", "user", "file.base.path", "")
	f.apply(f.expect([]string{"file.base: create", "file.user: create"}, nil, base("old"), user))
	f.choice = only("a")
	plan := f.expect([]string{"file.base: replace"}, nil, base("new"), user)
	f.wantShown(plan, "file.base (former object) stays for a later plan, as file.user is left out")
	f.apply(plan)
	f.expect(nil, nil, base("new"), user)
	f.has("a/new", "a/old", "b/user")
	f.choice = nil
	f.apply(f.expect([]string{"file.user: update", "file.base (former object): delete"}, nil, base("new"), user))
	f.has("a/new", "b/user")
}

func TestTriggersOfWhatIsLeft(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.roots["b"] = "/"
	f.on("a", "b")
	log := f.path("log")
	action := "action \"command\" \"reload\" {\n  host = host.b\n  command = \"echo x >>" + log + "\"\n  triggered_by = [file.cause]\n}\n"
	f.choice = only("a")
	f.apply(f.expect([]string{"file.cause: create"}, nil, at("a", "cause", `"1"`, ""), action))
	f.contacted("a")
	f.wantNoFile("log")
	f.choice = only("b")
	f.apply(f.expect([]string{"action.command.reload: run"}, nil, at("a", "cause", `"1"`, ""), action))
	f.wantFile("log", "x\n")
}

func TestSavedPlanKeepsTheChoice(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.choice = only("a")
	blocks := []string{at("a", "one", `"1"`, ""), at("b", "two", `"2"`, "")}
	plan := f.expect([]string{"file.one: create"}, nil, blocks...)
	saved, err := plan.Save(f.configuration, "", nil)
	f.check(err)
	if saved.Options.Choice == nil || !strings.Contains(saved.Text, "Left out by -host=a") {
		t.Errorf("got %v and %q", saved.Options, saved.Text)
	}
	plan, diags := f.planned(Destroy, nil, blocks...)
	f.same(plan, diags, nil, nil)
	if plan.options.Choice != f.choice || !plan.options.Destroy {
		t.Errorf("got the options %v", plan.options)
	}
}

// TestChoiceWithProviders leaves out the objects of a provider that runs on this computer:
// their values come from the state, without reading them.
func TestChoiceWithProviders(t *testing.T) {
	o := newObjects(t)
	on := o.remote("on")
	hosts := "host \"on\" { address = \"on\" }\n"
	user := "resource \"file\" \"user\" {\n  host = host.on\n  path = \"/motd\"\n  content = test_thing.a.id\n}"
	o.choice = only("on")
	refused := func(want string, blocks ...string) {
		t.Helper()
		_, diags := o.planned(New, false, blocks...)
		wantDetail(t, diags, want)
	}
	thingA := func(size int) string { return thing("a", fmt.Sprintf("name = \"a\"\nsize = %d", size)) }
	refused("file.user needs test_thing.a, which is left out by -host=on and was never applied", hosts, thingA(1), user)
	o.choice = nil
	o.apply(o.expect([]string{"test_thing.a: create"}, hosts, thingA(1)))
	o.choice = only("on")
	plan := o.expect([]string{"file.user: create"}, hosts, thingA(1), user, thing("b", `name = "b"`))
	o.apply(plan)
	o.wantExists(on, true)
	refused("test_thing.a, which is left out by -host=on and has changes to make", hosts, thingA(2), user)
	// A data source of this computer is still read.
	o.expect([]string{"file.user: update"}, hosts, thingA(1), data(`name = "a"`), strings.Replace(user, "test_thing.a.id", `"${data.test_thing.a.id} read"`, 1))
}

// TestChoiceWithWaysThroughWhatIsLeft has a provider that runs on a machine that is left
// out, or that goes through it.
func TestChoiceWithWaysThroughWhatIsLeft(t *testing.T) {
	for name, tt := range map[string]struct {
		blocks func(o *objects, api string) string
		reason string
	}{
		"on it": {func(o *objects, _ string) string {
			return "host \"server\" {\n" + remote("web") + "\n}\nprovider \"test\" {\n  run_on = host.server\n  dir = \"" + o.dir + "\"\n}\n"
		}, `its provider "test" runs on host.server`},
		"through it": {func(o *objects, api string) string { return o.through(remote("web"), api) }, `its provider "test" goes through tunnel.api of host.server`},
	} {
		t.Run(name, func(t *testing.T) {
			o, _, api := newTunnelled(t, 0)
			o.agents = transporttest.Agents(t)
			o.choice = only("me")
			file := func(content string) string {
				return "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + o.path("s") + "\"\n  content = " + content + "\n}"
			}
			o.expect([]string{"file.s: create"}, tt.blocks(o, api), thing("a", `name = "a"`), data(`name = "a"`), file(`"x"`))
			_, diags := o.planned(New, false, tt.blocks(o, api), data(`name = "a"`), file("data.test_thing.a.id"))
			wantDetail(t, diags, "file.s needs data.test_thing.a, which is left out by -host=me and cannot be read, as "+tt.reason)
		})
	}
}

func TestFits(t *testing.T) {
	block := &provider.Block{
		Attributes: map[string]*provider.Attribute{"name": {Type: cty.String, Required: true}, "id": {Type: cty.String, Computed: true}, "note": {Type: cty.String, Optional: true}},
		Blocks:     map[string]*provider.NestedBlock{"rule": {Block: provider.Block{Attributes: map[string]*provider.Attribute{"port": {Type: cty.Number, Optional: true}, "id": {Type: cty.String, Computed: true}}}}},
	}
	text := func(value string) cty.Value {
		if value == "" {
			return cty.NullVal(cty.String)
		}
		return cty.StringVal(value)
	}
	object := func(name, id, note string, ports ...int64) cty.Value {
		rules := []cty.Value{}
		for _, port := range ports {
			rules = append(rules, cty.ObjectVal(map[string]cty.Value{"port": cty.NumberIntVal(port), "id": text(id)}))
		}
		list := cty.ListValEmpty(cty.Object(map[string]cty.Type{"port": cty.Number, "id": cty.String}))
		if len(rules) > 0 {
			list = cty.ListVal(rules)
		}
		return cty.ObjectVal(map[string]cty.Value{"name": text(name), "id": text(id), "note": text(note), "rule": list})
	}
	saved := object("a", "1", "n", 80, 81)
	for name, tt := range map[string]struct {
		declared cty.Value
		want     bool
	}{
		"same":                   {object("a", "", "n", 80, 81), true},
		"other value":            {object("b", "", "n", 80, 81), false},
		"value that is removed":  {object("a", "", "", 80, 81), false},
		"other value in a block": {object("a", "", "n", 80, 82), false},
		"fewer blocks":           {object("a", "", "n", 80), false},
		"no block":               {object("a", "", "n"), false},
		"computed and declared":  {object("a", "2", "n", 80, 81), false},
		"not known":              {cty.ObjectVal(map[string]cty.Value{"name": cty.UnknownVal(cty.String), "id": text(""), "note": text("n"), "rule": saved.GetAttr("rule")}), false},
	} {
		if got := fits(block, tt.declared, saved); got != tt.want {
			t.Errorf("%s: got %t", name, got)
		}
	}
}

// TestHostsOfTheSameMachine has two names for a machine: only the resources of the chosen one
// count.
func TestHostsOfTheSameMachine(t *testing.T) {
	f := newFleet(t, "a")
	second := "host \"second\" { address = \"a\" }\n"
	f.apply(f.expect([]string{"file.x: create", "file.y: create"}, nil, second, at("a", "x", `"1"`, ""), at("second", "y", `"1"`, "")))
	f.choice = only("a")
	f.expect([]string{"file.x: delete"}, nil, second)
	f.choice = only("second")
	f.expect([]string{"file.y: delete"}, nil, second)
}

// TestDataAfterWhatIsLeft reads a data source that comes after a resource of a machine that
// is left out, without contacting it.
func TestDataAfterWhatIsLeft(t *testing.T) {
	o := newObjects(t)
	motd := o.remote("off")
	o.made("a", "id of a")
	blocks := []string{"host \"off\" { address = \"off\" }\nresource \"file\" \"off\" {\n  host = host.off\n  path = \"/motd\"\n  content = \"x\"\n}", data("name = \"a\"\ndepends_on = [file.off]")}
	o.apply(o.expect([]string{"file.off: create"}, blocks...))
	o.wantExists(motd, true)
	delete(o.remotes, "off")
	o.choice = only("me")
	o.apply(o.expect([]string{"file.s: create"}, append(blocks, o.secret("data.test_thing.a.id"))...))
	o.content("id of a")
}
