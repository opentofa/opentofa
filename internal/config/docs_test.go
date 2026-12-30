// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
)

// readDocs reads the documentation of a directory that has these files. The
// error is the text shown to the user, with the source.
func readDocs(t *testing.T, files map[string]string) (*Docs, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	docs, diags := ReadDocs(dir)
	var text bytes.Buffer
	if err := hcl.NewDiagnosticTextWriter(&text, docs.Files, 0, false).WriteDiagnostics(diags); err != nil {
		t.Fatal(err)
	}
	return docs, text.String()
}

func TestDocsOfVariables(t *testing.T) {
	tests := []struct {
		name, body string
		want       VariableDocs
	}{
		{"required", `description = "A | b."`, VariableDocs{Description: "A | b.", Type: "any", Required: true}},
		{"host", `type = host`, VariableDocs{Type: "host", Required: true}},
		{"null", "type = string\ndefault = null", VariableDocs{Type: "string", Default: "null"}},
		{"order of the source", "default = { b = [1, -2], \"a.c\" = {}, d = \"x\" }", VariableDocs{Type: "any", Default: `{ b = [1, -2], "a.c" = {}, d = "x" }`}},
		{"heredoc", "type = string\ndefault = <<-EOT\n  a \"b\"\n    c\nEOT", VariableDocs{Type: "string", Default: `"a \"b\"\n  c\n"`}},
		{
			"object",
			"type = list(object({\n  # The name.\n  name = string\n  mode = optional(string, \"0644\")\n  size = optional(number)\n}))",
			VariableDocs{Type: `list(object({ name = string, mode = optional(string, "0644"), size = optional(number) }))`, Required: true},
		},
		{"sensitive", "type = string\ndefault = \"hidden\"\nsensitive = true", VariableDocs{Type: "string", Sensitive: true}},
		{
			"sensitive attribute",
			"type = object({ a = optional(string, \"hidden\") })\nsensitive = true",
			VariableDocs{Type: "object({ a = optional(string, ...) })", Required: true, Sensitive: true},
		},
		{
			"validations",
			"validation {\n  condition = var.a != \"\"\n  error_message = \"Not ${var.a}.\"\n}\nvalidation { condition = var.a !=   \"b\" }",
			VariableDocs{Type: "any", Required: true, Checks: []CheckDocs{{Message: "Not ${var.a}."}, {Condition: `var.a != "b"`}}},
		},
		{
			"sensitive condition",
			"sensitive = true\nvalidation { condition = var.a != \"hidden\" }",
			VariableDocs{Type: "any", Required: true, Sensitive: true, Checks: []CheckDocs{{}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := readDocs(t, map[string]string{"main.hcl": "variable \"a\" {\n" + tt.body + "\n}\n"})
			tt.want.Name = "a"
			if err != "" || len(docs.Variables) != 1 || !reflect.DeepEqual(docs.Variables[0], tt.want) {
				t.Errorf("got %+v and %q, want %+v", docs.Variables, err, tt.want)
			}
		})
	}
}

func TestDocsOfDeclarations(t *testing.T) {
	docs, err := readDocs(t, map[string]string{
		"b.hcl": "output \"z\" { value = var.undeclared }\noutput \"a\" {\n  value = 1\n  sensitive = true\n}\n",
		"a.hcl": `
providers {
  random = { source = "./missing" }
  tls    = { source = "hashicorp/tls", version = "~> 4.0" }
}
module "inner" { source = "../missing" }
resource "random_id" "a" { byte_length = 2 }
data "tls_certificate" "a" { url = "https://a" }
resource "file" "a" { host = var.host }
action "command" "a" { host = var.host }
action "command" "b" {
  for_each     = toset(["x"])
  host         = var.host
  triggered_by = [file.a, module.inner]
}
action "command" "c" {
  count = 2
  host  = var.host
}`,
	})
	if err != "" {
		t.Fatal(err)
	}
	if len(docs.Outputs) != 2 || docs.Outputs[0].Name != "z" || !docs.Outputs[1].Sensitive {
		t.Errorf("got the outputs %+v", docs.Outputs)
	}
	docs.Files, docs.Outputs = nil, nil
	want := &Docs{
		Actions: []ActionDocs{
			{Address: "action.command.a"},
			{Address: `action.command.b["KEY"]`, Triggers: []string{"file.a", "module.inner"}},
			{Address: "action.command.c[INDEX]"},
		},
		Resources: []string{"file", "random_id"},
		Data:      []string{"tls_certificate"},
		Providers: []SourceDocs{{Name: "random", Source: "./missing"}, {"tls", "hashicorp/tls", "~> 4.0"}},
		Modules:   []SourceDocs{{Name: "inner", Source: "../missing"}},
	}
	if !reflect.DeepEqual(docs, want) {
		t.Errorf("got %+v, want %+v", docs, want)
	}
}

func TestDocsHeader(t *testing.T) {
	const license = "# SPDX-License-Identifier: MIT\n# Copyright (c) 2026 Chris\n"
	tests := []struct{ name, text, want string }{
		{"after the license", license + "\n# One.\n# Two.\n\n# Three.\n", "One.\nTwo."},
		{"with the license", license + "#\n# One.\n#\n#   - two\n", "One.\n\n  - two"},
		{"only the license", license, ""},
		{"slashes", "// One.\r\n// Two.\r\n", "One.\nTwo."},
		{"block", "/**\n * One.\n *\n * Two.\n */\n\n# Three.\n", "One.\n\nTwo."},
		{"after a declaration", "locals {}\n# One.\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := readDocs(t, map[string]string{"main.hcl": tt.text, "a.hcl": "# Other.\nvariable \"a\" {}\n"})
			if err != "" || docs.Header != tt.want {
				t.Errorf("got %q and %q, want %q", docs.Header, err, tt.want)
			}
		})
	}
}

func TestDocsErrors(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"syntax", "locals {}\nvariable \"a\" {\n  type = \n}\n", "main.hcl line 3"},
		{"argument", "variable \"a\" {\n  typ = string\n}\n", "main.hcl line 2"},
		{"nothing", "# SPDX-License-Identifier: MIT\nlocals {}\n", "Nothing to document"},
		{"sensitive default", "variable \"a\" {\n  type = number\n  default = \"hidden\"\n  sensitive = true\n}\n", "main.hcl:3,13-21"},
		{"sensitive attribute", "variable \"a\" {\n  type = object({ b = optional(number, \"hidden\") })\n  sensitive = true\n}\n", "main.hcl:2,"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readDocs(t, map[string]string{"main.hcl": tt.text})
			if !strings.Contains(err, tt.want) || strings.Contains(err, "hidden") {
				t.Errorf("got %q, want %q in it", err, tt.want)
			}
		})
	}
	if _, err := readDocs(t, nil); !strings.Contains(err, "No configuration file") {
		t.Errorf("got %q for an empty directory", err)
	}
}
