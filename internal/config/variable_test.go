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

func TestDecodeVariables(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": `
variable "free" {}

variable "port" {
  description = "Port of the service."
  type        = number
  default     = "80"
}

variable "site" {
  type    = object({ name = string, tls = optional(bool, true) })
  default = { name = "www" }
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	free := config.Variables["free"]
	if free.Type != cty.DynamicPseudoType || free.Default != cty.NilVal {
		t.Errorf("free: got type %#v and default %#v, want neither", free.Type, free.Default)
	}
	port := config.Variables["port"]
	if port.Description != "Port of the service." || !port.Default.RawEquals(cty.NumberIntVal(80)) {
		t.Errorf("port: got %q and %#v", port.Description, port.Default)
	}
	if got := config.Variables["site"].Default.GetAttr("tls"); !got.RawEquals(cty.True) {
		t.Errorf("site.tls: got %#v, want the default of its type", got)
	}
}

func TestDecodeLocals(t *testing.T) {
	config, diags := load(t, map[string]string{
		"a.hcl": "locals {\n  a = 1\n}\n",
		"b.hcl": "locals {\n  b = 2\n  c = 3\n}\n",
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if len(config.Locals) != 3 {
		t.Errorf("got %d local values, want 3", len(config.Locals))
	}
}

func TestDecodeVariableErrors(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
		line int
	}{
		{"unknown type", "variable \"a\" {\n  type = text\n}\n", "Invalid type specification", 2},
		{"default of another type", "variable \"a\" {\n  type = number\n  default = \"b\"\n}\n", "a number is required", 3},
		{"reference in a default", "variable \"a\" {\n  default = local.b\n}\n", "Variables not allowed", 2},
		{"duplicate variable", "variable \"a\" {}\nvariable \"a\" {}\n", "var.a is already declared at", 2},
		{"duplicate local", "locals {\n  a = 1\n}\nlocals {\n  a = 2\n}\n", "local.a is already declared at", 5},
		{"reserved type", `resource "local" "a" { host = 1 }`, "Reserved resource type", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			wantError(t, diags, tt.want, tt.line)
		})
	}
}

func TestInputs(t *testing.T) {
	const text = `
variable "name" { default = "old" }
variable "port" { type = number }
variable "site" { type = object({ name = string, tls = optional(bool, true) }) }
locals { all = [var.name, var.port, var.site.tls] }
`
	tests := []struct {
		name   string
		inputs map[string]string
		want   string
	}{
		{"valid", map[string]string{"name": "42", "port": "80", "site": `{ name = "www" }`}, ""},
		{"unknown variable", map[string]string{"nam": "x"}, "var.nam, which is not declared"},
		{"wrong type", map[string]string{"port": `"ssh"`}, "a number is required"},
		{"not an expression", map[string]string{"port": "8 0"}, "Extra characters"},
		{"reference", map[string]string{"port": "local.port"}, "Variables not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			config, diags := Load(dir, tt.inputs, nil)
			if tt.want != "" {
				wantError(t, diags, tt.want, 0)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			want := cty.TupleVal([]cty.Value{cty.StringVal("42"), cty.NumberIntVal(80), cty.True})
			if got := config.Locals["all"].Value; !got.RawEquals(want) {
				t.Errorf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestInputsFromEnvironment(t *testing.T) {
	t.Setenv("TOFA_VAR_a", "environment")
	t.Setenv("TOFA_VAR_b", "environment")
	t.Setenv("TOFA_VAR_unknown", "ignored")
	dir := t.TempDir()
	text := "variable \"a\" { default = \"x\" }\nvariable \"b\" {}\nlocals { all = \"${var.a} ${var.b}\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	config, diags := Load(dir, map[string]string{"a": "option"}, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := config.Locals["all"].Value.AsString(); got != "option environment" {
		t.Errorf("got %q, want the option before the environment", got)
	}
}

// TestErrorsHideSensitiveDefaults checks that no error can show the line of a
// default that is sensitive.
func TestErrorsHideSensitiveDefaults(t *testing.T) {
	for name, text := range map[string]string{
		"type":       "variable \"a\" {\n  type = number\n  sensitive = true\n  default = \"hunter2\"\n}\n",
		"validation": "variable \"a\" {\n  sensitive = true\n  validation {\n    condition = \"hunter2\"\n    error_message = \"no\"\n  }\n  default = 1\n}\n",
	} {
		_, diags := load(t, map[string]string{"main.hcl": text})
		if !diags.HasErrors() {
			t.Errorf("%s: got no error", name)
		}
		for _, diagnostic := range diags {
			if diagnostic.Subject != nil || diagnostic.Context != nil || !strings.Contains(diagnostic.Detail, "main.hcl:") {
				t.Errorf("%s: got %v at %v, want the position in the text only", name, diagnostic, diagnostic.Subject)
			}
		}
	}
}
