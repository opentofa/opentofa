// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"slices"
	"testing"
)

func TestLifecycleErrors(t *testing.T) {
	inside := func(text string) string {
		return "host \"me\" { connection = \"local\" }\nvariable \"names\" { default = [] }\nresource \"file\" \"a\" {\n  host = host.me\n" + text + "\n}\n"
	}
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"two blocks", inside("  lifecycle {}\n  lifecycle {}"), "is already declared at", 6},
		{"another setting", inside("  lifecycle {\n    ignore_changes = all\n    create_first = true\n  }"), "precondition and postcondition: tofa does not have create_first", 7},
		{"a protection that depends on a variable", inside("  lifecycle { prevent_destroy = var.names }"), "without any variable", 5},
		{"a protection that is a list", inside("  lifecycle { prevent_destroy = [true] }"), "This is true or false", 5},
		{"a destroy that is not constant", inside("  lifecycle { destroy = length(var.names) > 0 }"), "This is true or false", 5},
		{"a trigger that is a variable", inside("  lifecycle { replace_triggered_by = [var.names] }"), "a list of references to resources", 5},
		{"a trigger that is a value", inside("  lifecycle { replace_triggered_by = [length(var.names)] }"), "a list of references to resources", 5},
		{"a trigger that is not in a list", inside("  lifecycle { replace_triggered_by = file.a }"), "list", 5},
		{"a trigger that is not declared", inside("  lifecycle { replace_triggered_by = [file.z.mode] }"), "file.z is not declared", 5},
		{"a trigger that is the resource", inside("  lifecycle { replace_triggered_by = [file.a] }"), "file.a -> file.a", 3},
		{"an order that is not constant", inside("  lifecycle { create_before_destroy = var.names }"), "This is true or false", 5},
		{"a protection that is null", inside("  lifecycle { prevent_destroy = null }"), "This is true or false", 5},
		{"another block", inside("  lifecycle {\n    condition {}\n  }"), "Blocks are not allowed here", 6},
		{"an action", inside("  lifecycle {\n    action_trigger {\n      events = [after_create]\n      actions = [action.command.a]\n    }\n  }"), "name this resource in the triggered_by of its action block", 6},
		{"a condition without condition", inside("  lifecycle {\n    precondition { error_message = \"\" }\n  }"), `"condition" is required`, 6},
		{"self too early", inside("  lifecycle {\n    precondition { condition = self.mode == \"\" }\n  }"), "only a postcondition has self", 6},
		{"self elsewhere", inside("  mode = self.path"), "self.path is not declared", 5},
		{"a condition on itself", inside("  lifecycle {\n    postcondition { condition = file.a.path != \"\" }\n  }"), "file.a -> file.a", 3},
		{"a condition on nothing", inside("  lifecycle {\n    postcondition { condition = file.b.path != \"\" }\n  }"), "file.b is not declared", 6},
		{"quotes", inside("  lifecycle { ignore_changes = [\"content\"] }"), "without quotes", 5},
		{"a variable", inside("  lifecycle { ignore_changes = var.names }"), "It has no variable", 5},
		{"an expression", inside("  lifecycle { ignore_changes = [content, upper(mode)] }"), "It has no variable", 5},
		{"a key that is not constant", inside("  lifecycle { ignore_changes = [tags[var.names]] }"), "It has no variable", 5},
		{"another word", inside("  lifecycle { ignore_changes = everything }"), "or the word all", 5},
		{"twice the same", inside("  lifecycle { ignore_changes = [content, mode, content] }"), "already in the list", 5},
		{"twice the same key", inside("  lifecycle { ignore_changes = [tags.a, tags[\"a\"]] }"), "already in the list", 5},
		{"expressions of a list", inside("  lifecycle { ignore_matches = [content] }"), "gives to names of arguments a list", 5},
		{"expressions of all", inside("  lifecycle { ignore_matches = all }"), "no word such as all", 5},
		{"expressions of a variable", inside("  lifecycle { ignore_matches = var.names }"), "It has no variable", 5},
		{"an argument of a variable", inside("  lifecycle { ignore_matches = { (var.names) = [\"a\"] } }"), "It has no variable", 5},
		{"an expression without list", inside("  lifecycle { ignore_matches = { content = \"a\" } }"), "a list of regular expressions", 5},
		{"an expression with a variable", inside("  lifecycle { ignore_matches = { content = [\"${var.names}\"] } }"), "It has no variable", 5},
		{"an expression with a function", inside("  lifecycle { ignore_matches = { content = [upper(\"a\")] } }"), "no function", 5},
		{"a number", inside("  lifecycle { ignore_matches = { content = [1] } }"), "a list of regular expressions", 5},
		{"no expression", inside("  lifecycle { ignore_matches = { content = [] } }"), `The list of "content" is empty: write an expression`, 5},
		{"a wrong expression", inside("  lifecycle {\n    ignore_matches = {\n      content = [\"a\", \"[0-9\"]\n    }\n  }"), "The expression \"[0-9\" cannot be used: error parsing regexp: missing closing ]", 7},
		{"an expression of nothing", inside("  lifecycle { ignore_matches = { content = [\"a*\"] } }"), "it matches the empty text", 5},
		{"an argument twice", inside("  lifecycle { ignore_matches = { content = [\"a\"], content = [\"b\"] } }"), "write all its expressions in one list", 5},
		{"an argument in both", inside("  lifecycle {\n    ignore_changes = [content]\n    ignore_matches = { content = [\"a\"] }\n  }"), "ignore_changes already ignores the whole argument \"content\"", 7},
		{"all and an argument", inside("  lifecycle {\n    ignore_matches = { content = [\"a\"] }\n    ignore_changes = all\n  }"), "keep it in one of the two", 6},
		{"a host", "host \"me\" {\n  connection = \"local\"\n  lifecycle {}\n}\n", `Only a resource or a data source has a lifecycle, not a block "host"`, 3},
		{"an action", "action \"command\" \"a\" {\n  lifecycle {}\n}\n", `not a block "action"`, 2},
		{"a module", "module \"a\" {\n  source = \"./a\"\n  lifecycle {}\n}\n", `not a block "module"`, 3},
		{"the settings of a provider, that may have one", "provider \"test\" {\n  lifecycle {}\n}\n", "is not in a providers block", 1},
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

func TestIgnoreMatches(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": `host "me" { connection = "local" }
resource "file" "some" {
  host = host.me
  lifecycle {
    ignore_changes = [mode]
    ignore_matches = {
      content = ["\\s+# [0-9]+", "b"]
      "owner" = ["c"]
    }
  }
}
resource "file" "none" {
  host = host.me
  lifecycle { ignore_matches = {} }
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	some := c.Resources["file.some"].Ignored
	if some == nil || len(some.Arguments) != 1 || len(some.Matches) != 2 {
		t.Fatalf("got %+v, want mode, content and owner", some)
	}
	if content := some.Matches[0]; content.Argument != "content" || !slices.Equal(content.Expressions, []string{`\s+# [0-9]+`, "b"}) {
		t.Errorf("got %+v, want the expressions of content", content)
	}
	if owner := some.Matches[1]; owner.Argument != "owner" || owner.Range.Start.Line != 8 {
		t.Errorf("got %+v, want owner", owner)
	}
	if none := c.Resources["file.none"].Ignored; none != nil {
		t.Errorf("got %+v, want nothing", none)
	}
}
