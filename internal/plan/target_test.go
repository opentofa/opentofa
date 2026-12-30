// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
)

func targeted(targets ...string) *Choice { return &Choice{Targets: targets} }

func onCommand(name, trigger, more string) string {
	return "action \"command\" \"" + name + "\" {\n  host = host.a\n  command = \"" + name + "\"\n  triggered_by = [" + trigger + "]\n  " + more + "\n}\n"
}

func TestAimsAt(t *testing.T) {
	for _, tt := range []struct {
		target, address string
		want            bool
	}{
		{"file.a", "file.a", true},
		{"file.a", "file.ab", false},
		{"file.a", `file.a["x"]`, true},
		{`file.a["x"]`, `file.a["x"]`, true},
		{`file.a["x"]`, `file.a["y"]`, false},
		{`file.a["x"]`, "file.a", false},
		{"file.a", "file.a (former object)", true},
		{"file.a", "file.a[?]", true},
		{`file.a["x"]`, "file.a[?]", true},
		{`file.b["x"]`, "file.a[?]", false},
		{"module.m", `module.m["x"].file.a`, true},
		{"module.m", "module.mm.file.a", false},
		{"module.m", "file.a", false},
		{`module.m["x"]`, "module.m[?].file.a[?]", true},
		{`module.m["x"].file.a`, "module.m[?].file.a[?]", true},
		{`module.m["x"].file.a["y"]`, "module.m[?].file.a[?]", true},
		{`module.m["x"].file.b`, "module.m[?].file.a[?]", false},
		{`module.m["a.b"].module.n`, `module.m["a.b"].module.n.file.a`, true},
		{"action.command.a", "action.command.a", true},
	} {
		target, err := state.ParseAddress(tt.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := aimsAt(target, tt.address); got != tt.want {
			t.Errorf("%s and %s: got %t, want %t", tt.target, tt.address, got, tt.want)
		}
	}
}

func TestTarget(t *testing.T) {
	f := newFleet(t, "a", "b", "c")
	blocks := []string{
		at("a", "base", `"1"`, ""), at("a", "top", "file.base.path", ""), at("a", "other", `"1"`, ""),
		at("b", "many", "each.key", `for_each = toset(["x", "y"])`), at("c", "last", `"1"`, ""),
		"output \"top\" { value = file.top.path }\noutput \"last\" { value = file.last.path }\n",
	}
	blocks[3] = strings.Replace(blocks[3], `"/many"`, `"/${each.key}"`, 1)
	f.choice = targeted("file.top", `file.many["x"]`)
	plan := f.expect([]string{"file.base: create", `file.many["x"]: create`, "file.top: create"}, nil, blocks...)
	f.contacted("a", "b")
	f.wantShown(plan, "Plan: 3 to create.\nLeft out by -target=file.top -target=file.many[\"x\"]: hosts: 2, resources and actions: 3.\n"+
		"The rest was not looked at, and may have changes to make: plan again without -target.\n")
	text, err := plan.Describe()
	f.check(err)
	var shown description
	f.check(json.Unmarshal(text, &shown))
	if want := []string{"file.last", `file.many["y"]`, "file.other"}; !slices.Equal(shown.LeftOut, want) || !slices.Equal(shown.Choice.Targets, f.choice.Targets) {
		t.Errorf("got %v and %v, want %v", shown.LeftOut, shown.Choice, want)
	}
	// A saved plan is only applied with the same targets.
	saved, err := plan.Save(f.configuration, "", nil)
	f.check(err)
	f.choice = targeted(`file.many["x"]`, "file.top")
	if err := saved.Check(f.expect([]string{"file.base: create", `file.many["x"]: create`, "file.top: create"}, nil, blocks...)); err == nil {
		t.Error("the plan is accepted for other targets")
	}
	f.choice = targeted("file.top", `file.many["x"]`)
	f.check(saved.Check(f.expect([]string{"file.base: create", `file.many["x"]: create`, "file.top: create"}, nil, blocks...)))
	f.apply(plan)
	f.has("a/base", "a/top", "b/x")
	if outputs := f.saved().Outputs; outputs["top"] == nil || outputs["last"] != nil {
		t.Errorf("got the outputs %v", outputs)
	}
	f.wantShown(f.expect(nil, nil, blocks...), "No changes: what is chosen matches the configuration.\n", "The rest was not looked at")

	// It goes with the hosts.
	f.choice = &Choice{Hosts: []string{"b"}, Targets: []string{"file.many", "file.last"}}
	f.apply(f.expect([]string{`file.many["y"]: create`}, nil, blocks...))
	f.contacted("b")
	f.choice.Targets = []string{"file.last"}
	f.refuses("nothing fits -host=b -target=file.last together", blocks...)
	f.choice = targeted("file.top", "file.none", "module.m")
	f.refuses("nothing in the configuration nor in the state fits -target=file.none, -target=module.m", blocks...)

	// What is no longer declared is only removed when it is named.
	f.choice = targeted("file.other")
	f.expect([]string{"file.other: create"}, nil, blocks[0], blocks[2])
	f.choice = targeted("file.base")
	f.refuses("file.base cannot be removed before file.top on host.a, which needs it and is left out by -target=file.base. Choose it too, with -target=file.top")
	f.choice = targeted("file.many")
	f.apply(f.expect([]string{`file.many["y"]: delete`, `file.many["x"]: delete`}, nil, blocks[:3]...))
	f.has("a/base", "a/top")
}

func TestDestroyTarget(t *testing.T) {
	f := newFleet(t, "a", "b")
	blocks := []string{at("a", "base", `"1"`, ""), at("a", "top", "file.base.path", ""), at("b", "other", `"1"`, ""), "output \"o\" { value = file.top.path }\n"}
	f.apply(f.expect([]string{"file.base: create", "file.other: create", "file.top: create"}, nil, blocks...))
	f.choice = targeted("file.base")
	_, diags := f.planned(Destroy, nil, blocks...)
	wantDetail(t, diags, "file.base cannot be removed before file.top on host.a")
	f.choice = targeted("file.none")
	_, diags = f.planned(Destroy, nil, blocks...)
	wantDetail(t, diags, "nothing in the state fits -target=file.none")
	// What it depends on stays.
	f.choice = targeted("file.top")
	plan, diags := f.planned(Destroy, nil, blocks...)
	f.same(plan, diags, []string{"file.top: delete"}, nil)
	f.contacted("a")
	f.apply(plan)
	f.has("a/base", "b/other")
	if f.saved().Outputs["o"] == nil {
		t.Error("the outputs are lost")
	}
	// To record what is there looks at what it depends on.
	f.check(os.WriteFile(filepath.Join(f.roots["a"], "base"), []byte("2"), 0o600))
	f.check(os.WriteFile(filepath.Join(f.roots["b"], "other"), []byte("2"), 0o600))
	f.choice = targeted("file.base")
	plan, diags = f.planned(Options{RefreshOnly: true}.Plan, nil, blocks...)
	f.same(plan, diags, []string{"file.base: refresh"}, nil)
	f.contacted("a")
}

func TestTargetOfARenamedResource(t *testing.T) {
	f := newFleet(t, "a")
	f.apply(f.expect([]string{"file.x: create", "file.z: create"}, nil, at("a", "x", `"1"`, ""), at("a", "z", `"1"`, "")))
	renamed := strings.Replace(at("a", "x", `"1"`, ""), `"file" "x"`, `"file" "y"`, 1)
	f.choice = targeted("file.x")
	f.refuses("file.x becomes file.y, which is left out by -target=file.x: choose -target=file.y instead", renamed)
	f.choice = targeted("file.y")
	plan := f.expect([]string{"file.y: rename"}, nil, renamed)
	if left := plan.LeftOut(); !slices.Equal(left, []string{"file.z"}) {
		t.Errorf("got %q left out", left)
	}
	f.apply(plan)
	if saved := f.saved().Resources; saved["file.x"] != nil || saved["file.y"] == nil || saved["file.z"] == nil {
		t.Errorf("got %v", saved)
	}
}

// TestTargetWithActions checks that what a change triggers is done, and nothing else.
func TestTargetWithActions(t *testing.T) {
	r := newRolling(t, "a", "b")
	blocks := []string{
		at("a", "one", `"1"`, ""), at("a", "two", `"1"`, ""), at("b", "three", `"1"`, ""),
		onCommand("on_one", "file.one", ""), onCommand("on_two", "file.two", ""),
		"action \"health_check\" \"a\" {\n  host = host.a\n  command = \"well a\"\n}\naction \"health_check\" \"b\" {\n  host = host.b\n  command = \"well b\"\n}\n",
	}
	r.choice = targeted("file.one")
	plan := r.expect([]string{"file.one: create", "action.command.on_one: run", "action.health_check.a: run"}, nil, blocks...)
	r.apply(plan)
	if !slices.Contains(r.runs, "a: on_one") || slices.Contains(r.runs, "a: on_two") {
		t.Errorf("got %q", r.runs)
	}
	r.expect(nil, nil, blocks...)

	// The others wait for their own trigger. An action comes with what triggers it.
	r.choice = targeted("action.command.on_two")
	r.expect([]string{"file.two: create", "action.command.on_two: run", "action.health_check.a: run"}, nil, blocks...)

	// What it needs is not chosen for it.
	r.choice = targeted("file.one")
	needs := strings.Replace(onCommand("on_one", "file.one", ""), `"on_one"`+"\n", "file.two.path\n", 1)
	r.refuses("action.command.on_one needs file.two, which is left out by -target=file.one and was never applied. Choose it too, with -target=file.two",
		at("a", "one", `"2"`, ""), blocks[1], needs)
}

// TestTargetOfAnActionAfterRemovals has an action that is done once two files are removed.
func TestTargetOfAnActionAfterRemovals(t *testing.T) {
	r := newRolling(t, "a")
	files := []string{at("a", "one", `"1"`, ""), at("a", "two", `"1"`, "")}
	action := onCommand("after", "file.one, file.two", "on_delete = true")
	plan := r.expect([]string{"file.one: create", "file.two: create", "action.command.after: run"}, nil, append(files, action)...)
	r.apply(plan)
	r.runs = nil
	r.choice = targeted("file.one")
	r.apply(r.expect([]string{"file.one: delete"}, nil))
	if len(r.runs) > 0 || r.saved().Actions["action.command.after"] == nil {
		t.Errorf("got %q, want the action to wait for the other file", r.runs)
	}
	r.choice = targeted("file.two")
	r.apply(r.expect([]string{"file.two: delete", "action.command.after: run"}, nil))
	if !slices.Equal(r.runs, []string{"a: after"}) || r.saved().Actions["action.command.after"] != nil {
		t.Errorf("got %q", r.runs)
	}
}

func TestTargetOfObjects(t *testing.T) {
	o := newObjects(t)
	a := thing("a", "name = \"a\"\nsize = 1")
	b := thing("b", "name = \"b-${test_thing.a.size}\"")
	c := thing("c", "for_each = toset([test_thing.b.name])\nname = \"c-${each.key}\"")
	d := thing("d", "name = \"d\"")
	o.choice = targeted("test_thing.b")
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, a, b, c, d))
	o.choice = nil
	o.apply(o.expect([]string{`test_thing.c["b-1"]: create`, "test_thing.d: create"}, a, b, c, d))

	// Another value of what is chosen gives other instances.
	larger := thing("a", "name = \"a\"\nsize = 2")
	o.choice = targeted("test_thing.c")
	o.expect([]string{"test_thing.a: update", "test_thing.b: replace", `test_thing.c["b-2"]: create`, `test_thing.c["b-1"]: delete`}, larger, b, c, d)
	o.choice = targeted(`test_thing.c["b-1"]`)
	o.expect([]string{`test_thing.c["b-1"]: delete`}, larger, b, c, d)
	// What is left out is not read, even if it is gone.
	o.check(os.RemoveAll(filepath.Join(o.dir, "d")))
	o.choice = targeted("test_thing.a")
	plan := o.expect([]string{"test_thing.a: update"}, larger, b, c, d)
	if left := plan.LeftOut(); !slices.Equal(left, []string{"test_thing.b", `test_thing.c["b-1"]`, `test_thing.c["b-2"]`, "test_thing.d"}) {
		t.Errorf("got %q left out", left)
	}
	o.apply(plan)
	o.choice = nil
	o.expect([]string{"test_thing.b: replace", `test_thing.c["b-2"]: create`, `test_thing.c["b-1"]: delete`}, larger, b, c, d)
}

// TestTargetWithUnknownInstances never takes an instance for one that is no longer declared.
func TestTargetWithUnknownInstances(t *testing.T) {
	o := newObjects(t)
	block := func(from string) string { return thing("c", "for_each = toset(["+from+"])\nname = each.key") }
	o.apply(o.expect([]string{`test_thing.c["x"]: create`}, block(`"x"`)))
	o.choice = targeted(`test_thing.c["x"]`)
	source := thing("new", "name = \"n\"")
	_, diags := o.planned(New, false, source, block("test_thing.new.id"))
	if !diags.HasErrors() || !strings.Contains(diags.Error(), "test_thing.c") {
		t.Errorf("got %v, want an error about the instances", diags)
	}

	// Nor does it give the object of one to something else.
	file := func(name, more string) string {
		return "resource \"file\" \"" + name + "\" {\n  host = host.me\n  path = \"" + o.path("f") + "\"\n  content = \"1\"\n  " + more + "\n}\n"
	}
	many := func(from string) string { return file("many", "for_each = toset(["+from+"])") }
	o.choice = nil
	o.apply(o.expect([]string{`file.many["x"]: create`, `test_thing.c["x"]: delete`}, many(`"x"`)))
	o.choice = targeted("file.other")
	_, diags = o.planned(New, false, source, many("test_thing.new.id"), file("other", ""))
	if !strings.Contains(diags.Error(), "file.many[?] has a count or a for_each that is only known after") {
		t.Errorf("got %v, want an error about the instances", diags)
	}
}

func TestTargetOfAData(t *testing.T) {
	o := newObjects(t)
	one, two := thing("one", "name = \"one\""), thing("two", "name = \"two\"")
	o.apply(o.expect([]string{"test_thing.one: create", "test_thing.two: create"}, one, two))
	read := func(name string) string {
		return "data \"test_thing\" \"" + name + "\" {\n  name = \"" + name + "\"\n}\n"
	}
	first := thing("first", "name = \"first-${data.test_thing.one.id}\"")
	// The former value of an output stays.
	o.apply(o.expect(nil, one, two, read("two"), "output \"two\" { value = data.test_thing.two.id }\n"))
	before, err := o.store.Read()
	o.check(err)
	missing := thing("second", "name = \"second-${data.test_thing.none.id}\"")
	outputs := "output \"none\" { value = data.test_thing.none.id }\noutput \"two\" { value = data.test_thing.none.id }\n"
	unread := strings.Replace(read("none"), "}\n", "  lifecycle {\n    postcondition {\n      condition = self.id == \"no\"\n      error_message = \"No.\"\n    }\n  }\n}\n", 1)
	o.choice = targeted("test_thing.first")
	// The other source has nothing to read: it is not read.
	o.apply(o.expect([]string{"test_thing.first: create"}, one, two, read("one"), unread, first, missing, outputs))
	saved, err := o.store.Read()
	o.check(err)
	if saved.Objects["test_thing.first"] == nil || saved.Outputs["none"] != nil || string(saved.Outputs["two"].Value) != string(before.Outputs["two"].Value) {
		t.Errorf("got %v and %v", saved.Objects, saved.Outputs)
	}
}

// TestTargetBeforeItsSystem never changes a machine whose system is left out and does not run.
func TestTargetBeforeItsSystem(t *testing.T) {
	p := newPowered(t)
	all := installed(aFile, aNote)
	for _, target := range []string{"file.note", "file.a_motd"} {
		p.choice = targeted(target)
		_, diags := p.planned(New, false, all)
		wantDetail(t, diags, target+" waits for system.debian, which is left out by -target="+target+" and does not run yet. Choose it too, with -target=system.debian")
	}
	if len(p.reached) > 0 || p.writes > 0 || p.restarts > 0 {
		t.Fatalf("got %q reached, %d writes and %d restarts", p.reached, p.writes, p.restarts)
	}
	// The disk comes before the system in any plan.
	p.choice = targeted("disk.system")
	p.expect([]string{"test_thing.power: create", "disk.system: create"}, all)
	// What the system needs comes with it, and what is on the machine after it.
	p.choice = targeted("system.debian", "file.note")
	plan := p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create", "file.note: create"}, all)
	p.shows(plan, "and RESTARTS vm.", "once system.debian runs")
	p.apply(plan)
	if p.restarts != 1 || p.writes != 1 {
		t.Errorf("got %d restarts and %d writes", p.restarts, p.writes)
	}
	// Once it runs, nothing waits for it.
	p.choice = targeted("file.a_motd")
	p.apply(p.expect([]string{"file.a_motd: create"}, all))
	if p.restarts != 1 || p.writes != 1 {
		t.Errorf("got %d restarts and %d writes, want none more", p.restarts, p.writes)
	}
}

func TestTargetsAndMaxRemoved(t *testing.T) {
	f := newInventory(t, "a", "b", "c", "d")
	f.made("a", "b", "c", "d")
	f.choice = targeted(`file.motd["b"]`)
	f.refuses(`max_removed allows 1: 3 of the 4 hosts of host.m: m["b"], m["c"], m["d"]`, inventory("lifecycle { max_removed = 1 }", "a")...)
	f.expect([]string{`file.motd["b"]: delete`}, nil, inventory("lifecycle { max_removed = 1 }", "a", "c", "d")...)
	// Nothing leaves: the others do not matter.
	f.choice = targeted(`file.motd["a"]`)
	f.expect(nil, nil, inventory("lifecycle { max_removed = 1 }", "a")...)
}

// TestTargetAfterAnUnfinishedRollout keeps a machine unfinished when only a part of it is done.
func TestTargetAfterAnUnfinishedRollout(t *testing.T) {
	r := newRolling(t, "a", "b", "c")
	plan := r.roll(1, "0", r.files("1", 2)...)
	r.breaks("a")
	if _, err := r.changed(plan); err == nil {
		t.Fatal("nothing failed")
	}
	r.wantUnfinished("a")
	r.fails = nil
	r.choice = targeted("file.a0", "file.b0")
	plan = r.roll(1, "0", r.files("1", 2)...)
	r.wantShown(plan, "Not finished by the last apply in waves, and left out, or some of it: a.\n", "Waves: a | b.")
	if _, err := r.changed(plan); err != nil {
		t.Fatal(err)
	}
	r.wantUnfinished("a")
	r.choice = targeted("file.a0", "file.a1")
	if _, err := r.changed(r.roll(1, "0", r.files("1", 2)...)); err != nil {
		t.Fatal(err)
	}
	r.wantUnfinished()
}

func TestReplaceWithATarget(t *testing.T) {
	f := newFleet(t, "a")
	one, two := at("a", "one", `"1"`, ""), at("a", "two", `"1"`, "")
	f.apply(f.expect([]string{"file.one: create", "file.two: create"}, nil, one, two))
	f.choice, f.replaced = targeted("file.one"), []string{"file.one"}
	f.expect([]string{"file.one: replace"}, nil, one, two)
	f.replaced = []string{"file.two"}
	f.refuses("file.two is to be replaced and is left out by -target=file.one", one, two)
}

// TestTargetKeepsWhatTheRestNeeds replaces an object that something left out needs.
func TestTargetKeepsWhatTheRestNeeds(t *testing.T) {
	o := newObjects(t)
	a := func(name string) string { return thing("a", "name = \""+name+"\"\n"+first) }
	b := thing("b", "name = \"b-${test_thing.a.id}\"")
	trigger := thing("c", "name = \"c\"\n"+triggeredBy("test_thing.a"))
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create", "test_thing.c: create"}, a("a"), b, trigger))
	o.choice = targeted("test_thing.a")
	o.apply(o.expect([]string{"test_thing.a: replace"}, a("new"), b, trigger))
	for _, name := range []string{"a", "new"} {
		if _, err := os.Stat(providertest.Path(o.dir, name)); err != nil {
			t.Error(err)
		}
	}
	saved, err := o.store.Read()
	o.check(err)
	if saved.Objects["test_thing.a (former object)"] == nil || !saved.Objects["test_thing.c"].Tainted {
		t.Errorf("got %v, want the former object kept and what it replaces marked", saved.Objects)
	}
	o.expect(nil, a("new"), b, trigger)
	o.choice = nil
	o.apply(o.expect([]string{"test_thing.b: replace", "test_thing.c: replace", "test_thing.a (former object): delete"}, a("new"), b, trigger))
	if _, err := os.Stat(providertest.Path(o.dir, "a")); err == nil {
		t.Error("the former object is still there")
	}
}

// TestTargetWithoutAProvider does not configure a provider that nothing chosen needs.
func TestTargetWithoutAProvider(t *testing.T) {
	o := newObjects(t)
	broken := "provider \"test\" { dir = \"/dev/null/none\" }\n"
	o.choice = targeted("file.s")
	o.apply(o.expect([]string{"file.s: create"}, o.secret(`"1"`), thing("a", "name = \"a\""), broken))
}

// TestTargetsReadAfterAMachine has instances that are only known once a machine is read.
func TestTargetsReadAfterAMachine(t *testing.T) {
	o := newObjects(t)
	x, y := thing("x", "name = \"x\""), thing("y", "name = \"y\"")
	source := "data \"test_thing\" \"x\" {\n  name = \"x\"\n  depends_on = [file.s]\n}\n"
	o.apply(o.expect([]string{"file.s: create", "test_thing.x: create", "test_thing.y: create"}, o.secret(`"1"`), x, y))
	many := thing("many", "for_each = toset([\"${data.test_thing.x.id}1\", \"${data.test_thing.x.id}2\"])\nname = each.key")
	o.choice = targeted(`test_thing.many["id of x1"]`)
	plan := o.expect([]string{`test_thing.many["id of x1"]: create`}, o.secret(`"1"`), x, y, source, many)
	if left := plan.LeftOut(); !slices.Equal(left, []string{`test_thing.many["id of x2"]`, "test_thing.x", "test_thing.y"}) {
		t.Errorf("got %q left out", left)
	}
	o.apply(plan)
	// It is read once what it comes after is made again.
	o.choice, o.replaced = nil, []string{"file.s"}
	plan = o.expect([]string{"file.s: replace"}, o.secret(`"1"`), x, y, source, "output \"o\" { value = data.test_thing.x.id }\n", thing("many", "for_each = toset([\"id of x1\"])\nname = each.key"))
	if !plan.later["o"] {
		t.Error("the data source was read before the file is made again")
	}
}

// TestTargetBeforeInstances makes first what gives the instances of something else, which a
// plan of everything cannot tell.
func TestTargetBeforeInstances(t *testing.T) {
	o := newObjects(t)
	source, many := thing("new", "name = \"n\""), thing("c", "for_each = toset([test_thing.new.id])\nname = each.key")
	if _, diags := o.planned(New, false, source, many); !diags.HasErrors() {
		t.Fatal("the instances are known")
	}
	o.choice = targeted("test_thing.new")
	o.apply(o.expect([]string{"test_thing.new: create"}, source, many))
	o.choice = nil
	o.expect([]string{`test_thing.c["id of n"]: create`}, source, many)
}
