// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider_test

import (
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestReadData(t *testing.T) { each(t, testReadData) }

func testReadData(t *testing.T, program string) {
	p, _ := start(t, program)
	create(t, p, declare("a", cty.NumberIntVal(3), 80))
	find := func(name string) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(name).Mark("sensitive"), "size": cty.NullVal(cty.Number), "id": cty.NullVal(cty.String), "secret": cty.NullVal(cty.String)})
	}
	value, diags := p.ReadData(t.Context(), thing, find("a"))
	check(t, diags)
	if !value.GetAttr("size").RawEquals(cty.NumberIntVal(3)) || !value.GetAttr("id").RawEquals(cty.StringVal("id of a")) {
		t.Errorf("got %#v", value)
	}
	_, diags = p.ReadData(t.Context(), thing, find("b"))
	wantError(t, diags, "name: No object has this name.")
	check(t, p.ValidateData(t.Context(), thing, find("b")))
	wantError(t, p.ValidateData(t.Context(), thing, find("")), "name: A name is not empty.")
}
