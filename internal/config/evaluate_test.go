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

func TestEvaluate(t *testing.T) {
	dir := t.TempDir()
	text := `variable "secret" {
  default   = "hunter2"
  sensitive = true
}
variable "unset" { type = string }
locals { list = ["a", "b"] }
host "me" { connection = "local" }
action "command" "look" {
  host    = host.me
  command = "true"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, diags := Load(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	value, diags := c.Evaluate("<a>", `"${local.list[1]}-${length(local.list)}"`)
	if diags.HasErrors() || !value.RawEquals(cty.StringVal("b-2")) {
		t.Errorf("got %#v and %v", value, diags)
	}
	if value, diags = c.Evaluate("<a>", "[var.secret]"); diags.HasErrors() || !IsSensitive(value) {
		t.Errorf("got %#v and %v, want a sensitive value", value, diags)
	}
	if value, diags = c.Evaluate("<a>", "var.unset"); diags.HasErrors() || value.IsKnown() {
		t.Errorf("got %#v and %v, want an unknown value", value, diags)
	}
	for text, want := range map[string]string{
		"1 +": "Missing expression", "var.none": "var.none is not declared", "local": "A reference is",
		"action.command.look": "An action has no value", "each.key": "not declared", `tonumber(var.secret)`: "",
	} {
		_, diags := c.Evaluate("<a>", text)
		if !diags.HasErrors() || !strings.Contains(diags.Error(), want) || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("%s: got %v, want %q", text, diags, want)
		}
	}
}

func TestUnclosed(t *testing.T) {
	for text, want := range map[string]bool{
		"": false, "1": false, "[": true, "[1,\n": true, "[1,\n2]": false, "f(": true, "{\n a = [1]\n": true, `"("`: false, `"${1}"`: false, "1)": false, "<<A\ntext\n": true, "<<A\ntext\nA\n": false,
	} {
		if got := Unclosed(text); got != want {
			t.Errorf("%q: got %t, want %t", text, got, want)
		}
	}
}
