// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func condition(kind, condition, message string) string {
	return "lifecycle {\n    " + kind + " {\n      condition = " + condition + "\n      error_message = \"" + message + "\"\n    }\n  }"
}

func (o *objects) wantMade(name string, want bool) {
	o.Helper()
	if _, err := os.Stat(providertest.Path(o.dir, name)); (err == nil) != want {
		o.Errorf("%s: got made %t, want %t", name, err == nil, want)
	}
}

func (o *objects) fails(plan *Plan, want ...string) {
	o.Helper()
	err := o.try(plan)
	if err == nil {
		o.Fatalf("got no error, want %q", want)
	}
	for _, one := range want {
		if !strings.Contains(err.Error(), one) {
			o.Errorf("got %q, want %q in it", err, one)
		}
	}
}

func TestConditionsOfThePlan(t *testing.T) {
	l := newLab(t)
	file := func(kind, text string) string { return l.file("a", "a", "x", condition(kind, text, "Not like this.")) }
	l.apply(l.want([]string{"file.a: create"}, file("precondition", "true")))
	for _, kind := range []string{"precondition", "postcondition"} {
		_, diags := l.plan(file(kind, "1 > 2"))
		refused(t, diags, "The "+kind+" of file.a is false: Not like this.")
		refused(t, Check(l.load(file(kind, "1 > 2"))), "Not like this.")
	}
	l.want(nil, file("postcondition", `self.content == "x"`))
	// What is removed needs no condition.
	plan, diags := Destroy(l.load(file("precondition", "false")), l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.apply(plan)
	l.check(plan.Close())
	l.wantNoFile("a")
}

func TestConditionsOfTheApply(t *testing.T) {
	o := newObjects(t)
	a := thing("a", `name = "a"`)
	b := func(kind, text string) string { return thing("b", "name = \"b\"\n"+condition(kind, text, "Bad id.")) }
	c := thing("c", "name = \"c\"\ndepends_on = [test_thing.b]")

	// Before: nothing is made, nor what depends on it.
	blocks := []string{a, b("precondition", `test_thing.a.id == "other"`), c}
	plan := o.expect([]string{"test_thing.a: create", "test_thing.b: create", "test_thing.c: create"}, blocks...)
	o.shows(plan, "Conditions that are only known during the apply:\n  precondition of test_thing.b\n")
	o.fails(plan, "The precondition of test_thing.b is false: Bad id.", "changes not made because of a failure: 1")
	o.wantMade("a", true)
	o.wantMade("b", false)
	o.wantMade("c", false)
	_, diags := o.planned(New, false, blocks...)
	refused(t, diags, "The precondition of test_thing.b is false")

	// After: the object stays, and what depends on it waits.
	blocks[1] = b("postcondition", `self.id == "other"`)
	o.fails(o.expect([]string{"test_thing.b: create", "test_thing.c: create"}, blocks...), "The postcondition of test_thing.b is false: Bad id.")
	o.wantMade("b", true)
	o.wantMade("c", false)
	blocks[1] = b("postcondition", `self.id == "id of b"`)
	o.apply(o.expect([]string{"test_thing.c: create"}, blocks...))
	o.expect(nil, blocks...)
	_, diags = o.planned(Destroy, true, a, b("precondition", "false"), c)
	if diags.HasErrors() {
		t.Error(diags)
	}
}

func TestConditionOfAFile(t *testing.T) {
	o := newObjects(t)
	file := func(id string) string {
		return "resource \"file\" \"s\" {\n  host = host.me\n  path = \"" + o.path("s") + "\"\n  content = \"x\"\n  " + condition("precondition", `test_thing.a.id == "`+id+`"`, "Bad id.") + "\n}\n"
	}
	a := thing("a", `name = "a"`)
	o.fails(o.expect([]string{"test_thing.a: create", "file.s: create"}, a, file("other")), "The precondition of file.s is false: Bad id.")
	o.wantNoFile("s")
	o.apply(o.expect([]string{"file.s: create"}, a, file("id of a")))
}

func TestConditionsOfData(t *testing.T) {
	for _, tt := range []struct {
		name, kind, condition string
		plan                  bool
	}{
		{"before, in the plan", "precondition", "1 > 2", true},
		{"after, in the plan", "postcondition", "self.size > 1", true},
		{"before, in the apply", "precondition", `test_thing.a.id == "other"`, false},
		{"after, in the apply", "postcondition", `self.id == test_thing.a.id`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := newObjects(t)
			o.made("there", "first")
			read := data("name = \"there\"\n" + condition(tt.kind, tt.condition, "Bad source."))
			blocks := []string{thing("a", `name = "a"`), read, o.secret("data.test_thing.a.id")}
			const want = ` of data.test_thing.a is false`
			if tt.plan {
				_, diags := o.planned(New, false, blocks...)
				refused(t, diags, "The "+tt.kind+want, "Bad source.")
				return
			}
			o.fails(o.expect([]string{"test_thing.a: create", "file.s: create"}, blocks...), "The "+tt.kind+want, "Bad source.", "file.s: ")
			o.wantNoFile("s")
		})
	}

	o := newObjects(t)
	o.made("there", "first")
	read := data("name = \"there\"\n" + condition("precondition", `test_thing.a.id == "id of a"`, "Bad source."))
	o.apply(o.expect([]string{"test_thing.a: create", "file.s: create"}, thing("a", `name = "a"`), read, o.secret("data.test_thing.a.id")))
	o.content("first")
}

func TestConditionOfAnOutput(t *testing.T) {
	o := newObjects(t)
	output := func(id string) string {
		return "output \"a\" {\n  value = 1\n  precondition {\n    condition = test_thing.a.id == \"" + id + "\"\n    error_message = \"Bad id.\"\n  }\n}\n"
	}
	a := thing("a", `name = "a"`)
	o.fails(o.expect([]string{"test_thing.a: create"}, a, output("other")), "The precondition of output.a is false: Bad id.")
	saved, err := o.store.Read()
	o.check(err)
	if len(saved.Outputs) > 0 {
		t.Errorf("got the outputs %v", saved.Outputs)
	}
	// An error is not followed by others that it causes.
	_, diags := o.planned(New, false, a, output("other"), thing("b", "name = \"b\"\n"+condition("precondition", "1 > 2", "")), "output \"b\" {\n  value = 1\n  precondition { condition = test_thing.b.id != \"\" }\n}\n")
	if refused(t, diags, "The precondition of output.a is false: Bad id.", "The precondition of test_thing.b is false"); len(diags) != 2 {
		t.Errorf("got %v", diags)
	}
	o.apply(o.expect(nil, a, output("id of a")))
	if saved, err := o.store.Read(); err != nil || saved.Outputs["a"] == nil || string(saved.Outputs["a"].Value) != "1" {
		t.Error("the output is not saved")
	}
}

func TestConditionWithoutValue(t *testing.T) {
	l := newLab(t)
	_, diags := l.plan("variable \"a\" {}\n", l.file("a", "a", "x", condition("precondition", `var.a == ""`, "")))
	refused(t, diags, "A condition of file.a depends on a variable that has no value")
}
