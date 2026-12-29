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
