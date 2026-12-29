// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
)

func TestDataSource(t *testing.T) {
	c, diags := load(t, map[string]string{
		"main.hcl": declared + `
host "me" { connection = "local" }
resource "test_thing" "a" { name = "a" }
data "test_thing" "a" { name = test_thing.a.name }
data "test_thing" "each" {
  for_each = toset(["x", "y"])
  name     = each.key
}
resource "file" "f" {
  host    = host.me
  path    = "/f"
  content = data.test_thing.a.secret
}
output "each" { value = data.test_thing.each["x"].name }
output "all" { value = [for one in data.test_thing.each : one.name] }
output "id" { value = data.test_thing.a.id }
module "m" {
  source     = "./module"
  depends_on = [test_thing.a]
}
`,
		"module/m.hcl": `
providers { test = { source = "../terraform-provider-test" } }
data "test_thing" "inside" { name = "inside" }
output "name" { value = data.test_thing.inside.name }
`,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{"test_thing.a", "file.f"}; !slices.Equal(c.Order, want) {
		t.Errorf("got %v, want the resources only, %v", c.Order, want)
	}
	// What uses a data source comes after what it depends on.
	if got := c.Resources["file.f"]; !slices.Equal(got.Dependencies, []string{"test_thing.a"}) || !config.IsSensitive(got.Value.GetAttr("content")) {
		t.Errorf("got %v and %#v", got.Dependencies, got.Value)
	}
	if got := c.Outputs["each"].Value; got.AsString() != "x" {
		t.Errorf("got %#v", got)
	}
	if got := c.Outputs["all"].Value; got.LengthInt() != 2 {
		t.Errorf("got %#v", got)
	}
	if c.Outputs["id"].Value.IsKnown() {
		t.Error("nothing is read when the configuration is only checked")
	}
}

func TestDataSourceErrors(t *testing.T) {
	const file = "host \"me\" { connection = \"local\" }\nresource \"file\" \"f\" {\n  host = host.me\n  path = \"/f\"\n  content = \"\"\n}\n"
	for name, tt := range map[string]struct{ text, want string }{
		"type of tofa":      {`data "file" "a" {}`, `"file" belongs to none of the providers`},
		"unknown type":      {declared + `data "test_other" "a" {}`, `no data source "test_other". It has: test_thing.`},
		"declared twice":    {declared + strings.Repeat("data \"test_thing\" \"a\" { name = \"a\" }\n", 2), "data.test_thing.a is already declared"},
		"refused":           {declared + `data "test_thing" "a" { name = "" }`, "A name is not empty."},
		"missing argument":  {declared + `data "test_thing" "a" {}`, `"name" is required`},
		"not declared":      {`output "a" { value = data.test_thing.a.id }`, "data.test_thing.a is not declared."},
		"without a name":    {`output "a" { value = data.test_thing }`, "data.TYPE.NAME"},
		"type named data":   {`resource "data" "a" {}`, "cannot be a resource type"},
		"after a machine":   {declared + file + "data \"test_thing\" \"a\" {\n  name = \"a\"\n  depends_on = [file.f]\n}", "cannot wait for file.f, which is on a machine"},
		"depends_on data":   {declared + "data \"test_thing\" \"a\" { name = \"a\" }\nresource \"test_thing\" \"b\" {\n  name = \"b\"\n  depends_on = [data.test_thing.a]\n}", "list of references to resources, modules or actions"},
		"depends on itself": {declared + `data "test_thing" "a" { name = data.test_thing.a.id }`, "Dependency cycle"},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			if !diags.HasErrors() || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", diags, tt.want)
			}
		})
	}
}
