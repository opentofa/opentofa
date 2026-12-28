// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"strings"
	"testing"
)

func TestOutputs(t *testing.T) {
	config, err := loadText(t, `
variable "password" {
  default   = "secret"
  sensitive = true
}
host "a" { address = "10.0.0.1" }
output "address" {
  description = "Address of the machine."
  value       = host.a.address
}
output "url" {
  value     = "http://x:${var.password}@${host.a.address}"
  sensitive = true
}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := config.Outputs["address"]; got.Value.AsString() != "10.0.0.1" || got.Sensitive || got.Description == "" {
		t.Errorf("got %+v", got)
	}
	if got := config.Outputs["url"]; got.Value.AsString() != "http://x:secret@10.0.0.1" || !got.Sensitive {
		t.Errorf("got a sensitive output %v, want its value without mark", got.Sensitive)
	}
}

func TestOutputErrors(t *testing.T) {
	const secret = "variable \"s\" {\n  default = \"hidden\"\n  sensitive = true\n}\n"
	tests := []struct{ name, text, want string }{
		{"sensitive value", secret + "output \"a\" { value = var.s }", "it needs sensitive = true"},
		{"sensitive part", secret + "output \"a\" { value = { x = [var.s] } }", "it needs sensitive = true"},
		{"no value", "output \"a\" {}", "value"},
		{"twice", "output \"a\" { value = 1 }\noutput \"a\" { value = 2 }", "output.a is already declared"},
		{"reference to an output", "output \"a\" { value = 1 }\nlocals { b = output.a }", "output.a is not declared"},
		{"unknown reference", "output \"a\" { value = host.b }", "host.b is not declared"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadText(t, tt.text)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "hidden") {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}
