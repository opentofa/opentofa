// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"slices"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func without(addresses ...string) *Choice { return &Choice{Excludes: addresses} }

func TestExclude(t *testing.T) {
	f := newFleet(t, "a", "b")
	blocks := []string{
		at("a", "base", `"1"`, ""), at("a", "top", "file.base.path", ""), at("a", "last", "file.top.path", ""), at("a", "other", `"1"`, ""),
		at("b", "far", `"1"`, ""), "output \"top\" { value = file.top.path }\noutput \"other\" { value = file.other.path }\n",
	}
	f.choice = without("file.top", "file.far")
	plan := f.expect([]string{"file.base: create", "file.other: create"}, nil, blocks...)
	f.contacted("a")
	f.wantShown(plan, "Plan: 2 to create.\nLeft out by -exclude=file.top -exclude=file.far: hosts: 2, resources and actions: 3.\n"+
		"The rest was not looked at, and may have changes to make: plan again without -exclude.\n")
	saved, err := plan.Save(f.configuration, "", nil)
	f.check(err)
	f.choice = without("file.top")
	if err := saved.Check(f.expect([]string{"file.base: create", "file.far: create", "file.other: create"}, nil, blocks...)); err == nil {
		t.Error("the plan is accepted without what it leaves out")
	}
	f.apply(plan)
	f.has("a/base", "a/other")
	if outputs := f.saved().Outputs; outputs["top"] != nil || outputs["other"] == nil {
		t.Errorf("got %v, want the output of what was applied alone", outputs)
	}
	f.choice = without("file.none")
	_, diags := f.planned(New, nil, blocks...)
	wantDetail(t, diags, "fits -exclude=file.none")

	// With hosts, both must fit.
	f.choice = &Choice{Hosts: []string{"a"}, Excludes: []string{"file.last"}}
	f.expect([]string{"file.top: create"}, nil, blocks...)
	f.choice = nil
	f.apply(f.expect([]string{"file.far: create", "file.top: create", "file.last: create"}, nil, blocks...))
}

// TestExcludeOnRemovals checks that what is left out keeps what it needs.
func TestExcludeOnRemovals(t *testing.T) {
	f := newFleet(t, "a")
	base, top, other := at("a", "base", `"1"`, ""), at("a", "top", "file.base.path", ""), at("a", "other", `"1"`, "")
	f.apply(f.expect([]string{"file.base: create", "file.other: create", "file.top: create"}, nil, base, top, other))
	f.choice = without("file.top")
	f.expect([]string{"file.other: delete"}, nil)
	left, diags := f.planned(Destroy, nil)
	f.same(left, diags, []string{"file.other: delete"}, nil)
	f.choice = without("file.base")
	plan, diags := f.planned(Destroy, nil, base, top, other)
	f.same(plan, diags, []string{"file.top: delete", "file.other: delete"}, nil)
	f.apply(plan)
	f.has("a/base")
}

func TestExcludeWithActions(t *testing.T) {
	r := newRolling(t, "a")
	blocks := []string{
		at("a", "one", `"1"`, ""), at("a", "two", `"1"`, ""),
		onCommand("on_one", "file.one", ""), onCommand("on_both", "file.one, file.two", "on_delete = true"),
		"action \"health_check\" \"a\" {\n  host = host.a\n  command = \"well a\"\n}\n",
	}
	r.choice = without("file.one")
	r.apply(r.expect([]string{"file.two: create", "action.command.on_both: run", "action.health_check.a: run"}, nil, blocks...))
	if slices.Contains(r.runs, "a: on_one") {
		t.Errorf("got %q", r.runs)
	}
	r.choice = nil
	r.expect([]string{"file.one: create", "action.command.on_both: run", "action.command.on_one: run", "action.health_check.a: run"}, nil, blocks...)
	r.choice = without("action.command.on_one", "action.health_check.a")
	r.apply(r.expect([]string{"file.one: create", "action.command.on_both: run"}, nil, blocks...))

	// It is done once, after the last removal.
	r.choice = without("file.one")
	r.expect([]string{"file.two: delete"}, nil)
}

func TestExcludeOfObjects(t *testing.T) {
	o := newObjects(t)
	a := thing("a", "name = \"a\"\nsize = 1")
	b := thing("b", "name = \"b-${test_thing.a.size}\"")
	c := thing("c", "for_each = toset([test_thing.b.name])\nname = \"c-${each.key}\"")
	d := thing("d", "name = \"d\"")
	o.choice = without("test_thing.b")
	o.apply(o.expect([]string{"test_thing.a: create", "test_thing.d: create"}, a, b, c, d))
	o.choice = nil
	o.apply(o.expect([]string{"test_thing.b: create", `test_thing.c["b-1"]: create`}, a, b, c, d))
	o.choice = without("test_thing.d")
	o.expect([]string{`test_thing.c["b-1"]: delete`, "test_thing.b: delete", "test_thing.a: delete"})
}

// TestObjectsFromTheState checks that an object that its provider lost is only seen when it is
// read.
func TestObjectsFromTheState(t *testing.T) {
	o := newObjects(t)
	a := thing("a", "name = \"a\"\nsize = 1")
	o.apply(o.expect([]string{"test_thing.a: create"}, a))
	o.check(os.Remove(providertest.Path(o.dir, "a")))
	o.fromState = true
	o.shows(o.expect(nil, a), "what changed outside of tofa is not shown")
	o.expect([]string{"test_thing.a: update"}, thing("a", "name = \"a\"\nsize = 2"))
	o.fromState = false
	o.expect([]string{"test_thing.a: create"}, a)
}
