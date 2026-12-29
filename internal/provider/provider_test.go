// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider_test

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

func TestMain(m *testing.M) {
	transporttest.Serve()
	providertest.Main(m)
}

const thing = "test_thing"

// each runs a test with a provider of each version of the protocol.
func each(t *testing.T, test func(t *testing.T, program string)) {
	for version, program := range map[string]string{"version 5": providertest.Program(t), "version 6": providertest.Link6(t, t.TempDir())} {
		t.Run(version, func(t *testing.T) { test(t, program) })
	}
}

// start returns a provider that keeps its objects in a directory.
func start(t *testing.T, program string) (*provider.Provider, string) {
	t.Helper()
	p, err := provider.Start(t.Context(), program)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	dir := t.TempDir()
	check(t, p.Configure(t.Context(), cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal(dir), "api": cty.NullVal(cty.String)})))
	return p, dir
}

func check(t *testing.T, diags hcl.Diagnostics) {
	t.Helper()
	if diags.HasErrors() {
		t.Fatal(diags)
	}
}

func wantError(t *testing.T, diags hcl.Diagnostics, want string) {
	t.Helper()
	if !diags.HasErrors() || !strings.Contains(diags.Error(), want) {
		t.Errorf("got %v, want an error with %q", diags, want)
	}
}

func declare(name string, size cty.Value, ports ...int64) cty.Value {
	rules := cty.ListValEmpty(cty.Object(map[string]cty.Type{"port": cty.Number, "label": cty.String}))
	var list []cty.Value
	for _, port := range ports {
		list = append(list, cty.ObjectVal(map[string]cty.Value{"port": cty.NumberIntVal(port), "label": cty.NullVal(cty.String)}))
	}
	if len(list) > 0 {
		rules = cty.ListVal(list)
	}
	return cty.ObjectVal(map[string]cty.Value{
		"name": cty.StringVal(name), "size": size, "id": cty.NullVal(cty.String), "secret": cty.NullVal(cty.String), "rule": rules,
	})
}

func create(t *testing.T, p *provider.Provider, declared cty.Value) provider.Object {
	t.Helper()
	none := provider.Object{Value: cty.NullVal(p.Resources[thing].Type())}
	planned, diags := p.Plan(t.Context(), thing, none, declared)
	check(t, diags)
	made, diags := p.Apply(t.Context(), thing, none, planned.Object, declared)
	check(t, diags)
	return made
}

func TestSchema(t *testing.T) { each(t, testSchema) }

func testSchema(t *testing.T, program string) {
	p, _ := start(t, program)
	schema := p.Resources[thing]
	if schema.Version != 1 || !schema.Attributes["secret"].Sensitive || !schema.Attributes["name"].Required || !schema.Attributes["id"].Computed {
		t.Errorf("got %+v", schema)
	}
	if _, ok := schema.Attributes["rule"]; ok != (program != providertest.Program(t)) {
		t.Errorf("the rules are an attribute: %v", ok)
	}
	if got := schema.Type().AttributeType("rule"); !got.IsListType() {
		t.Errorf("got %#v, want a list of blocks", got)
	}
}

func TestObjectLifeCycle(t *testing.T) { each(t, testObjectLifeCycle) }

func testObjectLifeCycle(t *testing.T, program string) {
	p, dir := start(t, program)
	ctx := t.Context()
	none := provider.Object{Value: cty.NullVal(p.Resources[thing].Type())}
	declared := declare("a", cty.NumberIntVal(1), 80)

	planned, diags := p.Plan(ctx, thing, none, declared)
	check(t, diags)
	if planned.Value.GetAttr("id").IsKnown() || !planned.Value.GetAttr("name").RawEquals(cty.StringVal("a")) {
		t.Errorf("got %#v, want only the computed values to be unknown", planned.Value)
	}
	made, diags := p.Apply(ctx, thing, none, planned.Object, declared)
	check(t, diags)
	if got := made.Value.GetAttr("id"); !got.RawEquals(cty.StringVal("id of a")) || string(made.Private) != "private of a" {
		t.Errorf("got %#v and %q", got, made.Private)
	}

	// Nothing changes: the former computed values are proposed.
	found, diags := p.Read(ctx, thing, made)
	check(t, diags)
	planned, diags = p.Plan(ctx, thing, found, declared)
	check(t, diags)
	if !planned.Value.RawEquals(made.Value) || len(planned.Replace) > 0 {
		t.Errorf("got %#v, want no change", planned)
	}

	// The size changes in place, and the new rule has no label yet.
	changed := declare("a", cty.NumberIntVal(2), 80, 443)
	planned, diags = p.Plan(ctx, thing, found, changed)
	check(t, diags)
	rules := planned.Value.GetAttr("rule").AsValueSlice()
	if len(planned.Replace) > 0 || !rules[0].GetAttr("label").RawEquals(cty.StringVal("port 80")) || rules[1].GetAttr("label").IsKnown() {
		t.Errorf("got %#v", planned)
	}
	planned, diags = p.Plan(ctx, thing, found, declare("b", cty.NumberIntVal(1), 80))
	check(t, diags)
	if len(planned.Replace) != 1 || provider.PathText(planned.Replace[0]) != "name" {
		t.Errorf("got %v, want the name to need another object", planned.Replace)
	}

	gone, diags := p.Apply(ctx, thing, found, none, none.Value)
	check(t, diags)
	if _, err := os.Stat(providertest.Path(dir, "a")); !gone.Value.IsNull() || !os.IsNotExist(err) {
		t.Errorf("got %#v and %v, want no object", gone.Value, err)
	}
	if found, diags = p.Read(ctx, thing, made); diags.HasErrors() || !found.Value.IsNull() {
		t.Errorf("got %#v and %v, want no object", found.Value, diags)
	}
}

func TestUpgradeOfASavedObject(t *testing.T) { each(t, testUpgradeOfASavedObject) }

func testUpgradeOfASavedObject(t *testing.T, program string) {
	p, _ := start(t, program)
	value, diags := p.Upgrade(t.Context(), thing, 0, []byte(`{"title":"a","size":null,"id":"x","secret":"y","rule":[]}`))
	check(t, diags)
	if !value.GetAttr("name").RawEquals(cty.StringVal("a")) {
		t.Errorf("got %#v", value)
	}
}

func TestErrorsOfAProvider(t *testing.T) { each(t, testErrorsOfAProvider) }

func testErrorsOfAProvider(t *testing.T, program string) {
	p, dir := start(t, program)
	wantError(t, p.Validate(t.Context(), thing, declare("a", cty.NumberIntVal(-1))), "size: A size is 0 or more.")

	none := provider.Object{Value: cty.NullVal(p.Resources[thing].Type())}
	for name, exists := range map[string]bool{"refused": false, "half": true} {
		declared := declare(name, cty.NullVal(cty.Number))
		planned, diags := p.Plan(t.Context(), thing, none, declared)
		check(t, diags)
		made, diags := p.Apply(t.Context(), thing, none, planned.Object, declared)
		if !diags.HasErrors() || made.Value.IsNull() == exists {
			t.Errorf("%s: got %#v and %v", name, made.Value, diags)
		}
	}
	wantError(t, p.Configure(t.Context(), cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal(dir + "/none"), "api": cty.NullVal(cty.String)})), "dir: The directory does not exist.")
}

func TestSensitiveValuesReachTheProvider(t *testing.T) { each(t, testSensitiveValuesReachTheProvider) }

func testSensitiveValuesReachTheProvider(t *testing.T, program string) {
	p, _ := start(t, program)
	made := create(t, p, declare("a", cty.NumberIntVal(1).Mark("sensitive")))
	if !made.Value.GetAttr("size").RawEquals(cty.NumberIntVal(1)) {
		t.Errorf("got %#v", made.Value)
	}
}

func TestProgramThatIsNotAProvider(t *testing.T) {
	for _, program := range []string{"/bin/echo", t.TempDir() + "/none"} {
		if p, err := provider.Start(t.Context(), program); err == nil {
			p.Close()
			t.Errorf("%s was started as a provider", program)
		}
	}
}

func TestPlanKeepsWhatIsIgnored(t *testing.T) {
	each(t, func(t *testing.T, program string) {
		p, _ := start(t, program)
		size := cty.NumberIntVal
		ignored := provider.Ignored{Paths: []cty.Path{cty.GetAttrPath("size")}}
		for _, name := range []string{"a", providertest.Legacy} {
			planned, diags := p.PlanIgnoring(t.Context(), thing, provider.Object{Value: declare(name, size(1), 80)}, declare(name, size(2), 81), ignored)
			check(t, diags)
			if got := planned.Value.GetAttr("size"); !got.RawEquals(size(1)) || !planned.Declared.RawEquals(declare(name, size(1), 81)) {
				t.Errorf("%s: got the size %#v and the declaration %#v, want the former size", name, got, planned.Declared)
			}
		}
		planned, diags := p.PlanIgnoring(t.Context(), thing, provider.Object{Value: cty.NullVal(p.Resources[thing].Type())}, declare("a", size(2)), ignored)
		check(t, diags)
		if got := planned.Value.GetAttr("size"); !got.RawEquals(size(2)) {
			t.Errorf("creation: got %#v, want the declared size", got)
		}
	})
}
