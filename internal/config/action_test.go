// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestActions(t *testing.T) {
	const base = "host \"a\" { address = \"a\" }\nresource \"file\" \"b\" {\n  host = host.a\n  path = \"/b\"\n}\nresource \"file\" \"c\" {\n  host = host.a\n}\n"
	tests := []struct{ name, text, want string }{
		{"valid", "action \"command\" \"x\" {\n  host = host.a\n  command = file.b.path\n  triggered_by = [file.c]\n}\n", ""},
		{"no host", "action \"command\" \"x\" {}\n", "\"host\" is required"},
		{"unknown trigger", "action \"command\" \"x\" {\n  host = host.a\n  triggered_by = [file.d]\n}\n", "file.d is not declared"},
		{"not a resource", "action \"command\" \"x\" {\n  host = host.a\n  triggered_by = [host.a]\n}\n", "list of references to resources"},
		{"twice", "action \"command\" \"x\" { host = host.a }\naction \"command\" \"x\" { host = host.a }\n", "already declared"},
		{"depends_on an action", "resource \"file\" \"d\" {\n  host = host.a\n  depends_on = [action.command]\n}\n", "list of references to resources"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(base+tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			config, diags := Load(dir, nil, nil)
			if tt.want != "" {
				wantError(t, diags, tt.want, 0)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			action := config.Actions["action.command.x"]
			if !slices.Equal(action.Triggers, []string{"file.c"}) || !slices.Equal(action.Dependencies, []string{"file.b", "file.c"}) {
				t.Errorf("got the triggers %v and the dependencies %v", action.Triggers, action.Dependencies)
			}
			if len(config.Order) != 2 {
				t.Errorf("got %v, want the resources only", config.Order)
			}
		})
	}
}
