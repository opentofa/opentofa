// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBlockRules(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.hcl", `host "me" { connection = "local" }
resource "file" "a" {
  count = 0
  host  = host.me
  lifecycle { prevent_destroy = true }
}
module "none" {
  count  = 0
  source = "./inner"
  host   = host.me
}
module "missing" {
  count  = 0
  source = "./missing"
}
`)
	write("inner/main.hcl", `variable "host" { type = host }
resource "file" "b" {
  host = var.host
  lifecycle { prevent_destroy = "true" }
}
module "itself" { source = "../inner" }
`)
	c, diags := Load(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	rules := c.BlockRules()
	for address, want := range map[string]bool{
		"file.a":                              true,
		"file.a[3]":                           true,
		`file.a["x].file.b[\"y\"]"]`:          true,
		"file.b":                              false,
		"module.none[0].file.b":               true,
		`module.none["a"].file.b["b"]`:        true,
		"module.none[0].file.a":               false,
		"module.none[0].module.itself.file.b": false,
	} {
		rule, found, unread := rules.Of(address)
		if unread.HasErrors() || found != want || rule.PreventDestroy != want {
			t.Errorf("%s: got %+v, %v and %v, want %v", address, rule, found, unread, want)
		}
	}
	if _, _, unread := rules.Of("module.missing[0].file.a"); !unread.HasErrors() {
		t.Error("nothing tells that the module cannot be read")
	}
}
