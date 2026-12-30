// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"strings"
	"testing"
)

func TestConditions(t *testing.T) {
	const before = `variable "size" { default = 1 }
variable "secret" {
  default   = "x"
  sensitive = true
}
host "me" { connection = "local" }
resource "file" "a" {
  count   = 2
  host    = host.me
  path    = "/a${count.index}"
  content = "a"
  lifecycle {
`
	tests := []struct {
		name, text string
		// want holds a part of each error.
		want []string
	}{
		{"true", before + "    precondition { condition = var.size == 1 }\n    postcondition { condition = self.content == \"a\" }\n  }\n}\n", nil},
		{"false for an instance", before + "    precondition {\n      condition = count.index == 0\n      error_message = \"no ${count.index}\"\n    }\n  }\n}\n",
			[]string{"The precondition of file.a[1] is false; no 1"}},
		{"several", before + "    precondition { condition = var.size > 1 }\n    postcondition { condition = self.path == \"/a0\" }\n  }\n}\n",
			[]string{"The precondition of file.a[0] is false", "The precondition of file.a[1] is false"}},
		{"after", before + "    postcondition { condition = self.path == \"/a0\" }\n  }\n}\n", []string{"The postcondition of file.a[1] is false; The condition is false."}},
		{"no boolean", before + "    precondition { condition = \"a\" }\n  }\n}\n", []string{"bool is required", "bool is required"}},
		{"a secret in the message", before + "    precondition {\n      condition = count.index == 0\n      error_message = var.secret\n    }\n  }\n}\n", []string{"cannot use a sensitive value"}},
		{"an output", "output \"a\" {\n  value = 1\n  precondition {\n    condition = false\n    error_message = \"never\"\n  }\n}\n", []string{"The precondition of output.a is false; never"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, diags := load(t, map[string]string{"main.hcl": tt.text})
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			found := c.Failed()
			if len(found) != len(tt.want) {
				t.Fatalf("got %v, want %d errors", found, len(tt.want))
			}
			for i, want := range tt.want {
				if !strings.Contains(found[i].Error(), want) {
					t.Errorf("got %q, want %q in it", found[i], want)
				}
			}
		})
	}
}

// TestConditionProtectsItsBlock checks that the arguments that a false condition protects
// give no other error.
func TestConditionProtectsItsBlock(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": `variable "names" { default = [] }
host "me" { connection = "local" }
resource "file" "a" {
  host    = host.me
  path    = "/a"
  content = var.names[0]
  lifecycle {
    precondition {
      condition     = length(var.names) > 0
      error_message = "Give a name."
    }
  }
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if found := c.Failed(); len(found) != 1 || !strings.Contains(found.Error(), "Give a name.") {
		t.Errorf("got %v", found)
	}
}

func TestConditionOfAnUnknownValue(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": "variable \"a\" {}\noutput \"a\" {\n  value = 1\n  precondition { condition = var.a == \"\" }\n}\n"})
	if diags.HasErrors() || c.Failed().HasErrors() {
		t.Fatal(diags, c.Failed())
	}
	if waiting := c.Conditions.Waiting(); waiting[Moment{Address: "output.a"}] == nil {
		t.Errorf("got %v", waiting)
	}
}
