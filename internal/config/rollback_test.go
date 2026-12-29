// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRollback(t *testing.T) {
	for text, want := range map[string]string{
		"privileged = true\n rollback = 60":       "",
		"privileged = true\n rollback = null":     "",
		"privileged = true\n rollback = 5":        "from 10 to 600",
		"privileged = true\n rollback = 10.5":     "from 10 to 600",
		"privileged = true\n rollback = \"soon\"": "number is required",
		"rollback = 60":                           "privileged = true",
	} {
		dir := t.TempDir()
		text = "host \"a\" { address = \"a\" }\nresource \"file\" \"a\" {\n host = host.a\n path = \"/a\"\n content = \"\"\n " + text + "\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, diags := Load(dir, nil, nil)
		if want != "" {
			wantError(t, diags, want, 0)
		} else if diags.HasErrors() {
			t.Errorf("%s: %v", text, diags)
		}
	}
}
