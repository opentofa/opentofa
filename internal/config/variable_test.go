// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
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
