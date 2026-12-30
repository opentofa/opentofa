// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// ignoring is a block with each kind of attribute and of block.
func ignoring() *Block {
	rule := Block{Attributes: map[string]*Attribute{
		"port": {Type: cty.Number, Required: true}, "id": {Type: cty.String, Computed: true}, "label": {Type: cty.String, Optional: true, Computed: true},
	}}
	nested := &NestedBlock{Block: rule, Nesting: Map}
	return &Block{
		Attributes: map[string]*Attribute{
			"name": {Type: cty.String, Required: true},
			"id":   {Type: cty.String, Computed: true},
			"tags": {Type: cty.Map(cty.String), Optional: true},
			"list": {Type: cty.List(cty.String), Optional: true},
			"set":  {Type: cty.Set(cty.String), Optional: true},
			"pair": {Type: cty.Tuple([]cty.Type{cty.String, cty.Object(map[string]cty.Type{"a": cty.String})}), Optional: true},
			"any":  {Type: cty.DynamicPseudoType, Optional: true},
			"deep": {Type: cty.Map(cty.Object(map[string]cty.Type{"a": cty.String, "b": cty.String})), Optional: true},
			"by":   {Type: nested.valueType(), Nested: nested, Optional: true},
		},
		Blocks: map[string]*NestedBlock{
			"one": {Block: rule, Nesting: Single}, "rule": {Block: rule, Nesting: List}, "many": {Block: rule, Nesting: Set},
		},
	}
}

func reference(t *testing.T, text string) hcl.Traversal {
	t.Helper()
	traversal, diags := hclsyntax.ParseTraversalAbs([]byte(text), "", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	return traversal
}

func TestPathOfWhatIsIgnored(t *testing.T) {
	tests := []struct{ reference, want, problem string }{
		{"name", "name", ""},
		{`tags["Name"]`, `tags["Name"]`, ""},
		{"tags.Name", `tags["Name"]`, ""},
		{"list[0]", "list[0]", ""},
		{"pair[1].a", "pair[1].a", ""},
		{`deep["x"].a`, `deep["x"].a`, ""},
		{`any.spec[0]["x"]`, `any["spec"][0]["x"]`, ""},
		{"set", "set", ""},
		{"rule", "rule", ""},
		{"rule[0].port", "rule[0].port", ""},
		{"rule[0]", "rule[0]", ""},
		{"one.port", "one.port", ""},
		{`by["x"].port`, `by["x"].port`, ""},
		{"nothing", "", `the resource has no argument "nothing"`},
		{"rule[0].nothing", "", `rule[0] has no argument "nothing"`},
		{"name.part", "", "name has no parts"},
		{"set[0]", "", "set is a set"},
		{"many[0].port", "", "many is a set"},
		{`list["x"]`, "", "a number from 0"},
		{"list[0.5]", "", "a number from 0"},
		{"rule.port", "", "a number from 0"},
		{"pair[2]", "", "pair has fewer elements"},
		{"pair[1].b", "", "pair[1] has no such attribute"},
		{"one[0]", "", "one has no element"},
	}
	for _, tt := range tests {
		t.Run(tt.reference, func(t *testing.T) {
			path, computed, err := ignoring().Path(reference(t, tt.reference))
			if tt.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tt.problem) {
					t.Errorf("got %v, want %q", err, tt.problem)
				}
				return
			}
			if err != nil || computed || PathText(path) != tt.want {
				t.Errorf("got %s (%v, computed: %v), want %s", PathText(path), err, computed, tt.want)
			}
		})
	}
	for _, computed := range []string{"id", "rule[0].id"} {
		if _, only, err := ignoring().Path(reference(t, computed)); err != nil || !only {
			t.Errorf("%s: got %v (%v), want a computed attribute", computed, only, err)
		}
	}
}

func text(value string) cty.Value { return cty.StringVal(value) }

func texts(pairs ...string) cty.Value {
	values := map[string]cty.Value{}
	for i := 0; i < len(pairs); i += 2 {
		values[pairs[i]] = text(pairs[i+1])
	}
	if len(values) == 0 {
		return cty.MapValEmpty(cty.String)
	}
	return cty.MapVal(values)
}

func TestIgnoredPartsKeepTheirValue(t *testing.T) {
	block := ignoring()
	rule := func(port int64, id, label cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"port": cty.NumberIntVal(port), "id": id, "label": label})
	}
	none := cty.NullVal(cty.String)
	list := func(values ...cty.Value) cty.Value { return cty.ListVal(values) }
	deep := func(key, a, b string) cty.Value {
		return cty.MapVal(map[string]cty.Value{key: cty.ObjectVal(map[string]cty.Value{"a": text(a), "b": text(b)})})
	}
	unknownTags := cty.UnknownVal(cty.Map(cty.String))
	object := func(name string, value cty.Value) cty.Value {
		values := block.empty().AsValueMap()
		values["name"] = text("a")
		values[name] = value
		return cty.ObjectVal(values)
	}
	tests := []struct {
		name, attribute, path string
		prior, declared, want cty.Value
	}{
		{"an attribute", "name", "name", text("old"), text("new"), text("old")},
		{"one that is not declared", "name", "name", text("old"), none, text("old")},
		{"one that is new", "name", "name", none, text("new"), none},
		{"an unknown value", "name", "name", text("old"), cty.UnknownVal(cty.String), text("old")},
		{"a key", "tags", `tags["a"]`, texts("a", "1", "b", "1"), texts("a", "2", "b", "2"), texts("a", "1", "b", "2")},
		{"a key that is missing", "tags", `tags["a"]`, texts("a", "1"), texts("b", "2"), texts("a", "1", "b", "2")},
		{"a key that is new", "tags", `tags["a"]`, texts("b", "2"), texts("a", "2", "b", "2"), texts("b", "2")},
		{"the only key, new", "tags", `tags["a"]`, cty.NullVal(cty.Map(cty.String)), texts("a", "2"), texts()},
		{"a key, no map declared", "tags", `tags["a"]`, texts("a", "1", "b", "1"), cty.NullVal(cty.Map(cty.String)), texts("a", "1")},
		{"no such key, no map declared", "tags", `tags["a"]`, texts("b", "1"), cty.NullVal(cty.Map(cty.String)), cty.NullVal(cty.Map(cty.String))},
		{"a key of an unknown map", "tags", `tags["a"]`, texts("a", "1"), unknownTags, unknownTags},
		{"an unknown map", "tags", "tags", texts("a", "1"), unknownTags, texts("a", "1")},
		{"an element", "list", "list[1]", list(text("a"), text("b")), list(text("c"), text("d"), text("e")), list(text("c"), text("b"), text("e"))},
		{"an element that is missing", "list", "list[1]", list(text("a"), text("b")), list(text("c")), list(text("c"))},
		{"a set", "set", "set", cty.SetVal([]cty.Value{text("a")}), cty.SetVal([]cty.Value{text("b"), text("c")}), cty.SetVal([]cty.Value{text("a")})},
		{"a key of any value", "any", "any.a", cty.ObjectVal(map[string]cty.Value{"a": cty.True}), cty.ObjectVal(map[string]cty.Value{"b": text("x")}), cty.ObjectVal(map[string]cty.Value{"a": cty.True, "b": text("x")})},
		{"a part of an element", "deep", `deep["x"].a`, deep("x", "1", "1"), deep("x", "2", "2"), deep("x", "1", "2")},
		{"a part of a missing element", "deep", `deep["x"].a`, deep("x", "1", "1"), deep("y", "2", "2"), deep("y", "2", "2")},
		{"a part of an element of an empty map", "deep", `deep["x"].a`, deep("x", "1", "1"), cty.MapValEmpty(cty.Object(map[string]cty.Type{"a": cty.String, "b": cty.String})), cty.MapValEmpty(cty.Object(map[string]cty.Type{"a": cty.String, "b": cty.String}))},
		{"a part of a new element", "deep", `deep["x"].a`, deep("y", "1", "1"), deep("x", "2", "2"), deep("x", "2", "2")},
		{"a part of a block", "rule", "rule[0].port", list(rule(1, text("x"), text("l"))), list(rule(2, none, none)), list(rule(1, none, none))},
		// What only the provider gives cannot be declared.
		{"all the blocks", "rule", "rule", list(rule(1, text("x"), text("l"))), list(rule(2, none, none), rule(3, none, none)), list(rule(1, none, text("l")))},
		{"a block", "one", "one", rule(1, text("x"), text("l")), cty.NullVal(block.Blocks["one"].Type()), rule(1, none, text("l"))},
		{"a part of a missing block", "one", "one.port", cty.NullVal(block.Blocks["one"].Type()), rule(1, none, none), rule(1, none, none)},
		{"a set of blocks", "many", "many", cty.SetVal([]cty.Value{rule(1, text("x"), text("l"))}), cty.SetVal([]cty.Value{rule(2, none, none)}), cty.SetVal([]cty.Value{rule(1, none, text("l"))})},
		{"nested attributes", "by", "by", cty.MapVal(map[string]cty.Value{"x": rule(1, text("x"), text("l"))}), cty.MapVal(map[string]cty.Value{"y": rule(2, none, none)}), cty.MapVal(map[string]cty.Value{"x": rule(1, none, text("l"))})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, _, err := block.Path(reference(t, tt.path))
			if err != nil {
				t.Fatal(err)
			}
			prior, declared := object(tt.attribute, tt.prior), object(tt.attribute, tt.declared)
			got := block.declared(prior, declared, Ignored{Paths: []cty.Path{path}})
			if want := object(tt.attribute, tt.want); !got.RawEquals(want) {
				t.Errorf("got %#v\nwant %#v", got.GetAttr(tt.attribute), tt.want)
			}
			if got := block.declared(cty.NullVal(block.Type()), declared, Ignored{All: true}); !got.RawEquals(declared) {
				t.Errorf("creation: got %#v, want what is declared", got)
			}
		})
	}

	// What is proposed for an object that is wholly ignored is the object itself.
	for _, tt := range tests {
		if !tt.prior.IsKnown() {
			continue
		}
		values := object(tt.attribute, tt.prior).AsValueMap()
		values["id"] = text("made")
		prior := cty.ObjectVal(values)
		kept := block.declared(prior, object(tt.attribute, tt.declared), Ignored{All: true})
		if !kept.GetAttr("id").IsNull() {
			t.Errorf("%s: a computed value is declared", tt.name)
		}
		if got := proposed(block, prior, kept); !got.RawEquals(prior) {
			t.Errorf("%s: got %#v, want %#v", tt.name, got, prior)
		}
	}
}

func TestIgnoredMatches(t *testing.T) {
	block := ignoring()
	object := func(name cty.Value) cty.Value {
		values := block.empty().AsValueMap()
		values["name"] = name
		return cty.ObjectVal(values)
	}
	none, unknown := cty.NullVal(cty.String), cty.UnknownVal(cty.String)
	ignored := Ignored{Erase: map[string]func(string) string{"name": func(value string) string {
		before, _, _ := strings.Cut(value, "#")
		return before
	}}}
	if ignored.None() || !slices.Equal(ignored.Names(block), []string{"name"}) {
		t.Errorf("got %q, want the name", ignored.Names(block))
	}
	for _, tt := range []struct {
		name                  string
		prior, declared, want cty.Value
	}{
		{"only what is ignored", text("a#1"), text("a#2"), text("a#1")},
		{"the rest", text("a#1"), text("b#1"), text("b#1")},
		{"the rest and what is ignored", text("a#1"), text("b#2"), text("b#2")},
		{"nothing declared", text("#1"), none, none},
		{"nothing before", none, text("#1"), text("#1")},
		{"an unknown value", text("a#1"), unknown, unknown},
	} {
		if got := block.declared(object(tt.prior), object(tt.declared), ignored); !got.RawEquals(object(tt.want)) {
			t.Errorf("%s: got %#v, want %#v", tt.name, got.GetAttr("name"), tt.want)
		}
	}
	if got := block.declared(cty.NullVal(block.Type()), object(text("a#1")), ignored); !got.RawEquals(object(text("a#1"))) {
		t.Errorf("creation: got %#v", got)
	}
	if got := ignored.Without(object(text("a#1"))); !got.RawEquals(object(text("a"))) {
		t.Errorf("got %#v, want what is not ignored", got)
	}
	if null := cty.NullVal(block.Type()); !ignored.Without(null).RawEquals(null) {
		t.Error("an absent object changed")
	}
}
