// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestShowValue(t *testing.T) {
	secret := cty.StringVal("hunter2").Mark("a mark")
	for want, value := range map[string]cty.Value{
		`"a\n\u001b"`:              cty.StringVal("a\n\x1b"),
		"null":                     cty.NullVal(cty.String),
		"(sensitive value)":        secret,
		"(known after apply)":      cty.UnknownVal(cty.String),
		"[]":                       cty.ListValEmpty(cty.String),
		"{}":                       cty.EmptyObjectVal,
		"[(sensitive value)]":      cty.ListVal([]cty.Value{secret}),
		"[1, (known after apply)]": cty.TupleVal([]cty.Value{cty.NumberIntVal(1), cty.UnknownVal(cty.String)}),
		"{\n  a     = (sensitive value)\n  \"b c\" = true\n}": cty.ObjectVal(map[string]cty.Value{"a": secret, "b c": cty.True}),
	} {
		if got := ShowValue(value); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
