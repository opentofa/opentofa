// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validated = `variable "port" {
  type    = number
  default = 80
  validation {
    condition     = var.port > 0 && var.port < 65536
    error_message = "The port ${var.port} does not exist."
  }
}
variable "name" {
  default = "web"
  validation { condition = can(regex("^[a-z]+$", var.name)) }
}
variable "password" {
  default   = "long enough"
  sensitive = true
  validation {
    condition     = length(split("", var.password)) > 8
    error_message = "The password is too short."
  }
}
variable "unset" {
  type = string
  validation { condition = var.unset != "" }
}
`

func TestValidation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(validated), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, value, want string
		line              int
	}{
		{"port", "8080", "", 0},
		{"port", "70000", "Invalid value; The port 70000 does not exist.", 1},
		{"name", "a b", "The condition is false.", 9},
		{"password", "hunter2", "The password is too short.", 13},
		{"unset", "", "The condition is false.", 21},
	} {
		_, diags := Load(dir, map[string]string{tt.name: tt.value}, nil)
		if strings.Contains(diags.Error(), "a b") || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("%s: the refused value is in the error: %v", tt.name, diags)
		}
		if tt.want != "" {
			wantError(t, diags, tt.want, tt.line)
		} else if diags.HasErrors() {
			t.Errorf("%s = %q: got %v, want no error", tt.name, tt.value, diags)
		}
	}
}

func TestValidationInAModule(t *testing.T) {
	port, _, _ := strings.Cut(validated, "variable \"name\"")
	_, diags := loadTree(t, map[string]string{
		"main/main.hcl": "module \"a\" {\n source = \"../a\"\n port = 70000\n}\n",
		"a/main.hcl":    port,
	})
	// The error is where the caller gives the value.
	wantError(t, diags, "The port 70000 does not exist.", 3)
}

func TestValidationErrors(t *testing.T) {
	for text, want := range map[string]string{
		"variable \"a\" {\n validation {}\n}\n":                                             "\"condition\" is required",
		"variable \"b\" {}\nvariable \"a\" {\n validation { condition = var.b == 1 }\n}\n":  "only refers to its value, var.a",
		"variable \"a\" {\n default = 1\n validation { condition = var.a.b == 1 }\n}\n":     "Unsupported attribute",
		"variable \"a\" {\n default = 1\n validation { condition = \"abc\" }\n}\n":          "bool",
		"variable \"a\" {\n default = 1\n validation {\n condition = true\n b = 1\n }\n}\n": "Unsupported argument",
	} {
		_, diags := load(t, map[string]string{"a.hcl": text})
		wantError(t, diags, want, 0)
	}
}
