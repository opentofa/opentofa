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
		{"after an unknown action", "resource \"file\" \"d\" {\n  host = host.a\n  depends_on = [action.command.y]\n}\n", "action.command.y is not declared"},
		{"triggered by an action", "action \"command\" \"x\" {\n  host = host.a\n  triggered_by = [action.command.y]\n}\n", "list of references to resources or modules"},
		{"value of an action", "action \"command\" \"x\" {\n  host = host.a\n  command = \"a\"\n}\noutput \"o\" { value = action.command.x.command }\n", "An action has no value"},
		{"cycle through an action", "action \"command\" \"x\" {\n  host = host.a\n  triggered_by = [file.d]\n}\nresource \"file\" \"d\" {\n  host = host.a\n  depends_on = [action.command.x]\n}\n", "action.command.x -> file.d -> action.command.x"},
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

func TestActionAfterARemoval(t *testing.T) {
	for value, want := range map[string]string{"true": "", "[]": "bool required"} {
		dir := t.TempDir()
		text := "host \"a\" { address = \"a\" }\naction \"command\" \"x\" {\n  host = host.a\n  on_delete = " + value + "\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		config, diags := Load(dir, nil, nil)
		if want != "" {
			wantError(t, diags, want, 0)
		} else if diags.HasErrors() || !config.Actions["action.command.x"].OnDelete.True() {
			t.Errorf("got %v, want an action also done after a removal", diags)
		}
	}
}

func TestDependenciesOnActions(t *testing.T) {
	const text = `host "a" { address = "a" }
resource "file" "b" { host = host.a }
action "command" "x" {
  for_each     = toset(["1", "2"])
  host         = host.a
  triggered_by = [file.b]
}
resource "file" "one" {
  host       = host.a
  depends_on = [action.command.x["1"]]
}
resource "file" "all" {
  host       = host.a
  depends_on = [action.command.x]
}
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	config, diags := Load(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for address, want := range map[string][]string{
		"file.one": {`action.command.x["1"]`, "file.b"},
		"file.all": {`action.command.x["1"]`, `action.command.x["2"]`, "file.b"},
	} {
		if got := config.Resources[address].Dependencies; !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", address, got, want)
		}
	}
	if config.Order[0] != "file.b" {
		t.Errorf("got the order %v", config.Order)
	}
}
