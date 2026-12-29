// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func TestImport(t *testing.T) { each(t, testImport) }

func testImport(t *testing.T, program string) {
	p, _ := start(t, program)
	made := create(t, p, declare("a", cty.NumberIntVal(1), 80))
	for id, want := range map[string][]string{"a": nil, providertest.WithRule + "a": {"test_rule"}} {
		object, others, diags := p.Import(t.Context(), thing, id)
		check(t, diags)
		if !slices.Equal(others, want) {
			t.Errorf("%s: got the other types %q, want %q", id, others, want)
		}
		found, diags := p.Read(t.Context(), thing, object)
		check(t, diags)
		if !found.Value.RawEquals(made.Value) || string(found.Private) != string(made.Private) {
			t.Errorf("%s: got %#v and %q, want what was made", id, found.Value, found.Private)
		}
	}

	object, _, diags := p.Import(t.Context(), thing, "missing")
	check(t, diags)
	if found, diags := p.Read(t.Context(), thing, object); diags.HasErrors() || !found.Value.IsNull() {
		t.Errorf("got %#v and %v, want no object", found.Value, diags)
	}
}

func TestImportErrors(t *testing.T) { each(t, testImportErrors) }

func testImportErrors(t *testing.T, program string) {
	p, _ := start(t, program)
	for id, want := range map[string]string{
		"refused":         "name: This name is refused.",
		providertest.None: "it gave 0 objects of the type test_thing",
		providertest.WithRule + providertest.None:  "it gave 0 objects of the type test_thing",
		providertest.WithRule + providertest.Twice: "it gave 2 objects of the type test_thing",
	} {
		_, _, diags := p.Import(t.Context(), thing, id)
		wantError(t, diags, want)
		if strings.Contains(diags.Error(), providertest.WithRule) {
			t.Errorf("got the ID in %v", diags)
		}
	}
}
