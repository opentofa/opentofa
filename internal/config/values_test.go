// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestLoadUnit(t *testing.T) {
	dir := t.TempDir()
	text := `variable "x" { type = object({ size = number, name = optional(string, "none") }) }
variable "secret" {
  type      = number
  sensitive = true
}
variable "open" { default = 1 }
output "x" { value = "${var.x.name} ${var.x.size}" }
`
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOFA_VAR_x", "from the environment")
	x := Given{Value: cty.ObjectVal(map[string]cty.Value{"size": cty.StringVal("2")})}
	good := map[string]Given{"x": x, "secret": {Value: cty.NumberIntVal(3).Mark(sensitive)}}
	unit := &Unit{Dir: dir}
	first, diags := new(Stack).Load(unit, good, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	snapshot, err := first.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	second, diags := snapshot.Load(nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for _, configuration := range []*Config{first, second} {
		if got := configuration.Outputs["x"].Value; !got.RawEquals(cty.StringVal("none 2")) {
			t.Errorf("got %#v", got)
		}
	}
	if _, diags := new(Stack).Load(unit, map[string]Given{"x": {Value: cty.DynamicVal}, "secret": {Value: cty.UnknownVal(cty.String)}}, nil, nil); diags.HasErrors() {
		t.Errorf("unknown values: %v", diags)
	}
	for want, given := range map[string]Given{
		"var.nothing": {Value: cty.True},
		"var.open":    {Value: cty.NumberIntVal(3).Mark(sensitive)},
		"var.secret":  {Value: cty.StringVal("hunter2").Mark(sensitive)},
	} {
		_, diags := new(Stack).Load(unit, map[string]Given{"x": x, strings.TrimPrefix(want, "var."): given}, nil, nil)
		if !strings.Contains(diags.Error(), want) || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
}
