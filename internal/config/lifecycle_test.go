// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import "testing"

func TestLifecycleErrors(t *testing.T) {
	inside := func(text string) string {
		return "host \"me\" { connection = \"local\" }\nvariable \"names\" { default = [] }\nresource \"file\" \"a\" {\n  host = host.me\n" + text + "\n}\n"
	}
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"two blocks", inside("  lifecycle {}\n  lifecycle {}"), "is already declared at", 6},
		{"another setting", inside("  lifecycle {\n    ignore_changes = all\n    prevent_destroy = true\n  }"), "only has ignore_changes and ignore_matches: tofa does not have prevent_destroy", 7},
		{"another block", inside("  lifecycle {\n    precondition { condition = true }\n  }"), "tofa does not have precondition", 6},
		{"quotes", inside("  lifecycle { ignore_changes = [\"content\"] }"), "without quotes", 5},
		{"a variable", inside("  lifecycle { ignore_changes = var.names }"), "It has no variable", 5},
		{"an expression", inside("  lifecycle { ignore_changes = [content, upper(mode)] }"), "It has no variable", 5},
		{"a key that is not constant", inside("  lifecycle { ignore_changes = [tags[var.names]] }"), "It has no variable", 5},
		{"another word", inside("  lifecycle { ignore_changes = everything }"), "or the word all", 5},
		{"twice the same", inside("  lifecycle { ignore_changes = [content, mode, content] }"), "already in the list", 5},
		{"twice the same key", inside("  lifecycle { ignore_changes = [tags.a, tags[\"a\"]] }"), "already in the list", 5},
		{"a host", "host \"me\" {\n  connection = \"local\"\n  lifecycle {}\n}\n", `Only a resource has a lifecycle, not a block "host"`, 3},
		{"an action", "action \"command\" \"a\" {\n  lifecycle {}\n}\n", `not a block "action"`, 2},
		{"a module", "module \"a\" {\n  source = \"./a\"\n  lifecycle {}\n}\n", `not a block "module"`, 3},
		{"the settings of a provider, that may have one", "provider \"test\" {\n  lifecycle {}\n}\n", "is not in a providers block", 1},
		{"a data source", "data \"test_thing\" \"a\" {\n  lifecycle {}\n}\n", `not a block "data"`, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			wantError(t, diags, tt.want, tt.line)
		})
	}
}

func TestLifecycle(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": `host "me" { connection = "local" }
resource "file" "some" {
  host = host.me
  lifecycle { ignore_changes = [content, mode] }
}
resource "file" "all" {
  count = 1
  host  = host.me
  lifecycle { ignore_changes = all }
}
resource "file" "none" {
  host = host.me
  lifecycle {}
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	some, all := c.Resources["file.some"].Ignored, c.Resources["file.all[0]"].Ignored
	if some == nil || some.All || len(some.Arguments) != 2 || some.Arguments[1].RootName() != "mode" {
		t.Errorf("got %+v, want content and mode", some)
	}
	if all == nil || !all.All {
		t.Errorf("got %+v, want all", all)
	}
	if none := c.Resources["file.none"].Ignored; none != nil {
		t.Errorf("got %+v, want nothing", none)
	}
}
