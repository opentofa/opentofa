// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"encoding/json"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

func TestDescribe(t *testing.T) {
	five, err := readSchema5(&tfplugin5.Schema{Version: 2, Block: &tfplugin5.Schema_Block{
		Description: "A thing.", DescriptionKind: tfplugin5.StringKind_MARKDOWN,
		Attributes: []*tfplugin5.Schema_Attribute{{Name: "name", Type: []byte(`["list","string"]`), Required: true, Sensitive: true, Deprecated: true, Description: "Its name."}},
		BlockTypes: []*tfplugin5.Schema_NestedBlock{{TypeName: "rule", Nesting: tfplugin5.Schema_NestedBlock_SET, MaxItems: 3, Block: &tfplugin5.Schema_Block{}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	six, err := readSchema6(&tfplugin6.Schema{Block: &tfplugin6.Schema_Block{Attributes: []*tfplugin6.Schema_Attribute{{
		Name: "parts", Computed: true, DescriptionKind: tfplugin6.StringKind_MARKDOWN,
		NestedType: &tfplugin6.Schema_Object{Nesting: tfplugin6.Schema_Object_MAP, Attributes: []*tfplugin6.Schema_Attribute{{Name: "size", Type: []byte(`"number"`), Optional: true}}},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	described, err := (&Provider{Config: five, Resources: map[string]*Schema{"a_b": six}, Data: map[string]*Schema{"a_c": five}}).Describe()
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(described)
	if err != nil {
		t.Fatal(err)
	}
	thing := `{"version":2,"block":{"attributes":{"name":{"type":["list","string"],"description":"Its name.","description_kind":"plain","deprecated":true,"required":true,"sensitive":true}},` +
		`"block_types":{"rule":{"block":{"description_kind":"plain"},"nesting_mode":"set","max_items":3}},"description":"A thing.","description_kind":"markdown"}}`
	want := `{"provider":` + thing + `,"resource_schemas":{"a_b":{"version":0,"block":{"attributes":{"parts":{"nested_type":{"attributes":{"size":{"type":"number","description_kind":"plain","optional":true}},"nesting_mode":"map"},` +
		`"description_kind":"markdown","computed":true}},"description_kind":"plain"}}},"data_source_schemas":{"a_c":` + thing + `}}`
	if string(text) != want {
		t.Errorf("got  %s\nwant %s", text, want)
	}
}
