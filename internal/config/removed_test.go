// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import "testing"

func TestRemovedErrors(t *testing.T) {
	inside := func(from, rest string) string { return "removed {\n  from = " + from + "\n" + rest + "\n}\n" }
	const keep = "  lifecycle { destroy = false }"
	const address = "without quotes nor keys"
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"quotes", inside(`"file.a"`, keep), address, 2},
		{"a key", inside(`file.a["b"]`, keep), address, 2},
		{"a key of a module", inside("module.a[0].file.b", keep), address, 2},
		{"an attribute", inside("file.a.content", keep), address, 2},
		{"a type", inside("file", keep), address, 2},
		{"an action", inside("action.command.a", keep), address, 2},
		{"a variable", inside("var.a", keep), address, 2},
		{"no address", "removed {\n" + keep + "\n}\n", `"from" is required`, 1},
		{"no lifecycle", inside("file.a", ""), "has one lifecycle block", 1},
		{"two lifecycles", inside("file.a", keep+"\n"+keep), "has one lifecycle block", 1},
		{"another setting", inside("file.a", "  lifecycle { prevent_destroy = true }"), `"prevent_destroy" is not expected here`, 3},
		{"no constant", inside("file.a", "  lifecycle { destroy = var.a }"), "This is true or false", 3},
		{"twice", inside("file.a", keep) + inside("file.a", keep), "The removal of file.a is already declared at", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			if len(diags) > 1 {
				diags = diags[len(diags)-1:]
			}
			wantError(t, diags, tt.want, tt.line)
		})
	}
}
