// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestSnapshot(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"main.hcl": `variable "given" { type = string }
variable "environment" { type = string }
variable "list" { type = list(string) }
module "m" { source = "./m" }
output "all" { value = "${var.given} ${var.environment} ${var.list[0]} ${module.m.text} ${file("a.txt")}" }
`,
		"m/main.hcl": `output "text" { value = templatefile("b.tpl", { name = "b" }) }`,
		"a.txt":      "a",
		"m/b.tpl":    "template of ${name}",
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TOFA_VAR_environment", "env")
	first, diags := Load(dir, map[string]string{"given": "arg", "list": `["one"]`}, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	made, err := first.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(made)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOFA_VAR_environment", "changed")

	snapshot := &Snapshot{}
	if err := json.Unmarshal(text, snapshot); err != nil {
		t.Fatal(err)
	}
	again, diags := snapshot.Load(nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	// A configuration that comes from a snapshot is evaluated again like another.
	if again, diags = again.Again(); diags.HasErrors() {
		t.Fatal(diags)
	}
	if got, want := again.Outputs["all"].Value, cty.StringVal("arg env one template of b a"); !got.RawEquals(want) {
		t.Errorf("got %#v, want %#v", got, want)
	}

	delete(snapshot.Files, filepath.Join(dir, "m", "main.hcl"))
	_, diags = snapshot.Load(nil)
	if len(diags) == 0 || diags[0].Summary != "Missing file" {
		t.Errorf("got %v, want a missing file", diags)
	}
}
