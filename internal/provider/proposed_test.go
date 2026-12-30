// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestProposedKeepsTheComputedValues(t *testing.T) {
	inside := Block{Attributes: map[string]*Attribute{
		"port": {Type: cty.Number, Required: true},
		"id":   {Type: cty.String, Computed: true},
	}}
	rule := func(port int64, id string) cty.Value {
		value := cty.NullVal(cty.String)
		if id != "" {
			value = cty.StringVal(id)
		}
		return cty.ObjectVal(map[string]cty.Value{"port": cty.NumberIntVal(port), "id": value})
	}
	null := cty.NullVal(inside.Type())
	tests := []struct {
		name                  string
		nesting               Nesting
		prior, declared, want cty.Value
	}{
		{"single", Single, rule(1, "a"), rule(2, ""), rule(2, "a")},
		{"new single", Single, null, rule(2, ""), rule(2, "")},
		{"single that goes", Single, rule(1, "a"), null, null},
		{"list, by position", List, cty.ListVal([]cty.Value{rule(1, "a")}), cty.ListVal([]cty.Value{rule(2, ""), rule(1, "")}), cty.ListVal([]cty.Value{rule(2, "a"), rule(1, "")})},
		{"list of an unknown length", List, cty.ListVal([]cty.Value{rule(1, "a")}), cty.UnknownVal(cty.List(inside.Type())), cty.UnknownVal(cty.List(inside.Type()))},
		{"set, by what is declared", Set, cty.SetVal([]cty.Value{rule(1, "a"), rule(2, "b")}), cty.SetVal([]cty.Value{rule(2, ""), rule(3, "")}), cty.SetVal([]cty.Value{rule(2, "b"), rule(3, "")})},
		{"map, by key", Map, cty.MapVal(map[string]cty.Value{"x": rule(1, "a")}), cty.MapVal(map[string]cty.Value{"x": rule(2, ""), "y": rule(1, "")}), cty.MapVal(map[string]cty.Value{"x": rule(2, "a"), "y": rule(1, "")})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block := &Block{Blocks: map[string]*NestedBlock{"rule": {Block: inside, Nesting: tt.nesting}}}
			object := func(value cty.Value) cty.Value { return cty.ObjectVal(map[string]cty.Value{"rule": value}) }
			if got := proposed(block, object(tt.prior), object(tt.declared)); !got.RawEquals(object(tt.want)) {
				t.Errorf("got %#v, want %#v", got, object(tt.want))
			}
		})
	}
}

func TestTailKeepsTheEnd(t *testing.T) {
	var kept tail
	for range 3 {
		if _, err := kept.Write(append(make([]byte, maxTail), "end\n"...)); err != nil {
			t.Fatal(err)
		}
	}
	if got := kept.String(); len(got) > maxTail || got[len(got)-3:] != "end" {
		t.Errorf("got %d bytes", len(got))
	}
}
