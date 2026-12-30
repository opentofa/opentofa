// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestPrivileged(t *testing.T) {
	tests := []struct {
		name, argument string
		want           cty.Value
		wantError      string
	}{
		{"not set", "", cty.False, ""},
		{"true", "privileged = true", cty.True, ""},
		{"null", "privileged = null", cty.False, ""},
		{"reference", "privileged = local.root", cty.True, ""},
		{"no value yet", "privileged = var.root", cty.UnknownVal(cty.Bool), ""},
		{"wrong type", `privileged = "maybe"`, cty.NilVal, "a bool is required"},
		{"unknown reference", "privileged = local.rot", cty.NilVal, "local.rot is not declared"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			text := "variable \"root\" { type = bool }\nlocals { root = true }\nhost \"a\" { address = \"a\" }\n" +
				"resource \"file\" \"a\" {\n  host = host.a\n  " + tt.argument + "\n}\n"
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			config, diags := Load(dir, nil, nil)
			if tt.wantError != "" {
				wantError(t, diags, tt.wantError, 0)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if got := config.Resources["file.a"].Privileged; !got.RawEquals(tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}
