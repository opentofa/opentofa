// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
)

// imports imports an object with the blocks as the configuration.
func (o *objects) imports(address, id string, blocks ...string) (imported *Imported, diags hcl.Diagnostics) {
	o.Helper()
	_, diags = o.planned(func(configuration *config.Config, store *state.Store, _ Connect) (*Plan, hcl.Diagnostics) {
		var diags hcl.Diagnostics
		imported, diags = Import(configuration, store, address, id)
		return &Plan{engine: engineOf(configuration), machines: newMachines(o.connect)}, diags
	}, true, blocks...)
	return imported, diags
}

func (o *objects) imported(address, id string, blocks ...string) *Imported {
	o.Helper()
	imported, diags := o.imports(address, id, blocks...)
	if diags.HasErrors() {
		o.Fatal(diags)
	}
	return imported
}

func (o *objects) saved() map[string]*state.Object {
	o.Helper()
	saved, err := o.store.Read()
	o.check(err)
	return saved.Objects
}

// TestImportIsAsApplied checks that the state has the same thing whether tofa
// made the object or imported it.
func TestImportIsAsApplied(t *testing.T) {
	for _, version := range []string{"version 5", "version 6"} {
		t.Run(version, func(t *testing.T) {
			o := newObjects(t)
			rule := "rule { port = 80 }"
			if version == "version 6" {
				o.check(os.Remove(filepath.Join(o.configuration, "terraform-provider-test")))
				providertest.Link6(t, o.configuration)
				rule = "rule = [{ port = 80 }]"
			}
			blocks := []string{
				"variable \"size\" {\n  default = 1\n  sensitive = true\n}",
				thing("a", `name = "a"`),
				thing("b", "name = \"b\"\nsize = var.size\ndepends_on = [test_thing.a]\n"+rule),
			}
			o.apply(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, blocks...))
			applied := o.saved()["test_thing.b"]
			if len(applied.Private) == 0 || len(applied.DependsOn) != 1 || !slices.Equal(applied.Sensitive, []string{"secret", "size"}) || applied.SchemaVersion != 1 {
				t.Fatalf("got %+v, want something in each field", applied)
			}
			path := providertest.Path(o.dir, "b")
			before, err := os.Stat(path)
			o.check(err)

			recorded, err := o.store.Read()
			o.check(err)
			delete(recorded.Objects, "test_thing.b")
			o.check(o.store.Write(recorded))
			if got := o.imported("test_thing.b", "b", blocks...); got.ID != "id of b" || len(got.Others) > 0 {
				t.Errorf("got %+v", got)
			}
			if got := o.saved()["test_thing.b"]; !reflect.DeepEqual(got, applied) {
				t.Errorf("got %+v, want %+v", got, applied)
			}
			if after, err := os.Stat(path); err != nil || !after.ModTime().Equal(before.ModTime()) {
				t.Errorf("the object was written: %v", err)
			}
			o.expect(nil, blocks...)
		})
	}
}

func TestImportThenDifference(t *testing.T) {
	o := newObjects(t)
	o.made("a", "first")
	if got := o.imported("test_thing.a", providertest.WithRule+"a", thing("a", "name = \"a\"\nsize = 2")); !slices.Equal(got.Others, []string{"test_rule"}) {
		t.Errorf("got %+v, want the type of the other object", got)
	}
	plan := o.expect([]string{"test_thing.a: update"}, thing("a", "name = \"a\"\nsize = 2"))
	if text := o.shows(plan, "size: 1 -> 2"); strings.Contains(text, "drift") {
		t.Errorf("got a drift in:\n%s", text)
	}
	o.apply(plan)
	// It is deleted as any other one.
	o.apply(o.expect([]string{"test_thing.a: delete"}))
}

func TestImportOfAnInstance(t *testing.T) {
	o := newObjects(t)
	module := filepath.Join(o.configuration, "m")
	o.check(os.Mkdir(module, 0o700))
	o.check(os.WriteFile(filepath.Join(module, "main.hcl"), []byte("providers {\n  test = { source = \"../terraform-provider-test\" }\n}\nvariable \"name\" {}\n"+thing("in", "name = var.name")), 0o600))
	blocks := []string{
		thing("a", "for_each = toset([\"x\", \"y\"])\nname = each.key"),
		thing("c", "count = 2\nname = \"c${count.index}\""),
		"module \"m\" {\n  for_each = toset([\"one\"])\n  source = \"./m\"\n  name = each.key\n}",
	}
	addresses := map[string]string{`test_thing.a["x"]`: "x", "test_thing.c[1]": "c1", `module.m["one"].test_thing.in`: "one"}
	for address, name := range addresses {
		o.made(name, "id of "+name)
		if diags := o.failing(address, name, blocks...); diags != nil {
			t.Fatal(diags)
		}
	}
	saved := o.saved()
	if len(saved) != len(addresses) {
		t.Errorf("the state has %v", saved)
	}
	for address, name := range addresses {
		if saved[address] == nil || !strings.Contains(string(saved[address].Value), `"id of `+name+`"`) {
			t.Errorf("%s: got %+v", address, saved[address])
		}
	}
	for address, want := range map[string]string{
		"test_thing.a":                  `Its block declares: test_thing.a["x"], test_thing.a["y"].`,
		`test_thing.a["z"]`:             `Its block declares: test_thing.a["x"], test_thing.a["y"].`,
		`module.m["two"].test_thing.in`: "Declare it first.",
	} {
		if diags := o.failing(address, "x", blocks...); diags == nil || !strings.Contains(diags.Error(), want) {
			t.Errorf("%s: got %v, want %q", address, diags, want)
		}
	}
}

// failing returns the errors of an import, nil when there is none.
func (o *objects) failing(address, id string, blocks ...string) error {
	o.Helper()
	if _, diags := o.imports(address, id, blocks...); diags.HasErrors() {
		return diags
	}
	return nil
}

func TestImportErrors(t *testing.T) {
	const id = "a"
	declared := thing("a", `name = "a"`)
	tests := []struct {
		name, address, id, want string
		blocks                  []string
	}{
		{"address already managed", "test_thing.managed", id, "test_thing.managed is already in the state", nil},
		{"missing object", "test_thing.a", "missing", `the provider "test" finds no test_thing with this ID`, nil},
		{"refused by the provider", "test_thing.a", "refused", "This name is refused.", nil},
		{"no object of the type", "test_thing.a", providertest.WithRule + providertest.None, "it gave 0 objects of the type test_thing", nil},
		{"several objects", "test_thing.a", providertest.Twice, "it gave 2 objects of the type test_thing", nil},
		{"not declared", "test_thing.b", id, "test_thing.b is not a resource of the configuration. Declare it first.", nil},
		{"data source", "data.test_thing.a", id, "is not a resource of the configuration", []string{data(`name = "a"`)}},
		{"file", "file.web", id, "It needs no import: tofa apply starts to manage what is already there", []string{on("web", "")}},
		{"unknown type", "nothing.s", id, `There is no resource type "nothing"`, []string{"resource \"nothing\" \"s\" { host = host.me }"}},
		{"unknown instances", `test_thing.many["x"]`, id, "depends on a resource that does not exist yet", []string{thing("many", "for_each = toset([test_thing.a.id])\nname = each.key")}},
		{"address of the unknown instances", "test_thing.many[?]", id, "depends on a resource that does not exist yet", []string{thing("many", "for_each = toset([test_thing.a.id])\nname = each.key")}},
		{"unknown configuration of the provider", "test_thing.a", id, `The configuration of the provider "test" depends on what does not exist yet`, []string{"provider \"test\" { dir = var.dir }", "variable \"dir\" {}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newObjects(t)
			o.made(id, "first")
			managed := thing("managed", `name = "managed"`)
			o.apply(o.expect([]string{"test_thing.managed: create"}, managed))
			before, err := o.store.Read()
			o.check(err)
			blocks := append([]string{managed, declared}, tt.blocks...)
			if diags := o.failing(tt.address, tt.id, blocks...); diags == nil || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %v, want %q", diags, tt.want)
			}
			after, err := o.store.Read()
			o.check(err)
			if after.Serial != before.Serial || len(after.Objects) != 1 {
				t.Errorf("the state was changed: %+v", after)
			}
		})
	}
}
