// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"slices"
	"testing"
)

func TestDrawRemoval(t *testing.T) {
	o := newObjects(t)
	blocks := []string{
		"resource \"test_thing\" \"a\" { name = \"a\" }\n",
		o.file("b", "b", "b", "depends_on = [test_thing.a]"),
		"action \"command\" \"reload\" {\n  host = host.me\n  command = \"true\"\n  triggered_by = [file.b]\n}\n",
		o.file("c", "c", "c", "depends_on = [action.command.reload]"),
		o.file("alone", "alone", "", ""),
	}
	plan, diags := o.planned(New, false, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.apply(plan)
	saved, err := o.store.Read()
	o.check(err)

	after := map[string][]string{}
	shapes := map[string]string{}
	for _, node := range DrawRemoval(saved).Nodes {
		slices.Sort(node.After)
		after[node.ID], shapes[node.ID] = node.After, node.Shape
	}
	// The action is not removed: what comes after it waits for its causes too.
	for id, want := range map[string][]string{"test_thing.a": {"file.b"}, "file.b": {"file.c"}, "file.c": nil, "file.alone": nil} {
		if got, ok := after[id]; !ok || !slices.Equal(got, want) {
			t.Errorf("%s: got %q (%t), want %q", id, got, ok, want)
		}
	}
	if len(after) != 4 || shapes["test_thing.a"] != "component" || shapes["file.b"] != "" {
		t.Errorf("got %v and the shapes %v", after, shapes)
	}

	// The removals come in this order.
	plan, diags = o.planned(Destroy, true, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	position := map[string]int{}
	for i, change := range plan.Changes {
		position[change.Address] = i
	}
	for id, before := range after {
		for _, one := range before {
			if position[one] >= position[id] {
				t.Errorf("%s is removed before %s, in %v", id, one, position)
			}
		}
	}
}
