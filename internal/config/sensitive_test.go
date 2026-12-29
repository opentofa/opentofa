// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSensitive(t *testing.T) {
	const variables = "variable \"password\" {\n  sensitive = true\n}\nvariable \"port\" {\n  type = number\n  sensitive = true\n}\n"
	const host = "host \"a\" { address = \"a\" }\n"
	tests := []struct{ name, text, port, want string }{
		{"passed on", "locals { url = \"user:${var.password}@db\" }\n" + host + "resource \"file\" \"a\" {\n  host = host.a\n  content = local.url\n}\n", "1", ""},
		{"in a host", "host \"a\" { address = var.password }\n", "1", "cannot use a sensitive value"},
		{"in privileged", host + "resource \"file\" \"a\" {\n  host = host.a\n  privileged = var.port == 1\n}\n", "1", "cannot use a sensitive value"},
		{"wrong type", "", "\"hunter2\"", "is not shown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(variables+tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			config, diags := Load(dir, map[string]string{"password": "hunter2", "port": tt.port}, nil)
			if strings.Contains(diags.Error(), "hunter2") {
				t.Errorf("the value is in the error: %v", diags)
			}
			if tt.want != "" {
				wantError(t, diags, tt.want, 0)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if !IsSensitive(config.Resources["file.a"].Value) {
				t.Error("what is computed from a sensitive value is not sensitive")
			}
		})
	}
}

// TestErrorOfAFunction checks that the error of a function does not repeat a
// sensitive value, but still tells what is wrong with the others.
func TestErrorOfAFunction(t *testing.T) {
	for expression, hidden := range map[string]bool{
		"tonumber(var.password)":                                 true,
		"tonumber(local.derived)":                                true,
		"try(tonumber(var.password))":                            true,
		`file(var.password)`:                                     true,
		`templatefile("t.tpl", { value = var.password })`:        true,
		`[for one in split("", var.password) : tonumber(one)]`:   true,
		`[for one in ["1"] : tonumber("${one}${var.password}")]`: true,
		`tonumber("hunter2")`:                                    false,
		`[for one in ["hunter2"] : tonumber(one)]`:               false,
		`[var.password, tonumber("hunter2")]`:                    false,
	} {
		t.Run(expression, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range map[string]string{
				"t.tpl":    "${tonumber(value)}",
				"main.hcl": "variable \"password\" { sensitive = true }\nlocals { derived = \"x${var.password}\" }\noutput \"a\" {\n  sensitive = true\n  value = " + expression + "\n}\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, diags := Load(dir, map[string]string{"password": "hunter2"}, nil)
			if !diags.HasErrors() {
				t.Fatal("got no error")
			}
			want := `cannot convert "hunter2" to number`
			if hidden {
				want = "Its error is not shown"
			}
			for _, diagnostic := range diags {
				if !strings.Contains(diagnostic.Detail, want) || hidden && strings.Contains(diagnostic.Detail, `"h"`) {
					t.Errorf("got %q, want %q", diagnostic.Detail, want)
				}
			}
		})
	}
}
