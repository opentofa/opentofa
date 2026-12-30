// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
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

func TestDataSourceAfterMachines(t *testing.T) {
	c := &recorder{sources: map[string][]string{}}
	file := func(name, more string) string {
		return "resource \"file\" \"" + name + "\" {\n  host = host.me\n  path = \"/" + name + "\"\n  content = \"\"\n" + more + "}\n"
	}
	diags := loadWith(t, c, map[string]string{
		"main.hcl": `
providers { test = { source = "./terraform-provider-test" } }
provider "test" { dir = file.dir.path }
` + "host \"me\" { connection = \"local\" }\nhost \"other\" { address = file.a.path }\n" + file("dir", "") + file("a", "") + file("b", "  depends_on = [file.a]\n") + `
locals {
  first  = file.a.path
  second = local.first
  read   = data.test_thing.explicit.name
}
resource "test_thing" "a" {
  name       = "a"
  depends_on = [file.a]
}
action "command" "run" {
  host         = host.me
  command      = "true"
  triggered_by = [file.a]
}
data "test_thing" "explicit" {
  name       = "x"
  depends_on = [file.b, test_thing.a]
}
data "test_thing" "reference" { name = file.b.path }
data "test_thing" "local" { name = local.second }
data "test_thing" "host" { name = host.other.address }
data "test_thing" "action" {
  name       = "x"
  depends_on = [action.command.run]
}
data "test_thing" "object" { name = test_thing.a.name }
data "test_thing" "data" { name = local.read }
module "m" {
  source = "./module"
  host   = host.me
  name   = local.first
}
data "test_thing" "module" { name = module.m.name }
module "after" {
  source     = "./module"
  host       = host.me
  name       = "x"
  depends_on = [file.b]
}
`,
		"module/m.hcl": `
providers { test = { source = "../terraform-provider-test" } }
variable "host" { type = host }
variable "name" {}
resource "file" "in" {
  host    = var.host
  path    = "/in"
  content = ""
}
data "test_thing" "a" { name = var.name }
output "name" { value = var.name }
`,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	// The provider uses file.dir: its data sources do not wait for it.
	want := map[string][]string{
		"data.test_thing.explicit": {"file.b"}, "data.test_thing.reference": {"file.b"}, "data.test_thing.local": {"file.a"}, "data.test_thing.host": {"file.a"},
		"data.test_thing.action": {"action.command.run", "file.a"}, "data.test_thing.object": nil, "data.test_thing.data": nil,
		"module.m.data.test_thing.a": {"file.a"}, "data.test_thing.module": {"file.a", "module.m.file.in"}, "module.after.data.test_thing.a": {"file.b"},
	}
	for address, one := range want {
		if got := c.sources[address]; !slices.Equal(got, one) {
			t.Errorf("%s: got %q, want %q", address, got, one)
		}
	}
}

// recorder keeps what the data sources wait for.
type recorder struct {
	*plan.Engine
	sources map[string][]string
}

func (r *recorder) Data(source *config.Resource) (cty.Value, hcl.Diagnostics) {
	r.sources[source.Address()] = source.OnMachines
	return r.Engine.Data(source)
}

func TestDataSourceErrors(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"type of tofa":      {`data "file" "a" {}`, `"file" belongs to none of the providers`},
		"unknown type":      {declared + `data "test_other" "a" {}`, `no data source "test_other". It has: test_thing.`},
		"declared twice":    {declared + strings.Repeat("data \"test_thing\" \"a\" { name = \"a\" }\n", 2), "data.test_thing.a is already declared"},
		"refused":           {declared + `data "test_thing" "a" { name = "" }`, "A name is not empty."},
		"missing argument":  {declared + `data "test_thing" "a" {}`, `"name" is required`},
		"not declared":      {`output "a" { value = data.test_thing.a.id }`, "data.test_thing.a is not declared."},
		"without a name":    {`output "a" { value = data.test_thing }`, "data.TYPE.NAME"},
		"type named data":   {`resource "data" "a" {}`, "cannot be a resource type"},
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

func TestResourceWaitsForItsHostOnly(t *testing.T) {
	c, diags := load(t, map[string]string{
		"main.hcl": declared + `
resource "test_thing" "a" {
  for_each = toset(["x", "y"])
  name     = each.key
}
host "all" {
  for_each = toset(["x", "y"])
  address  = test_thing.a[each.key].id
}
resource "file" "each" {
  for_each = host.all
  host     = host.all[each.key]
  path     = "/f"
  content  = ""
}
resource "file" "value" {
  host    = host.all["x"]
  path    = "/g"
  content = host.all["y"].address
}
module "m" {
  source = "./module"
  host   = host.all["y"]
}
`,
		"module/m.hcl": `
variable "host" { type = host }
resource "file" "inside" {
  host    = var.host
  path    = "/h"
  content = ""
}
`,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for address, want := range map[string][]string{
		`file.each["x"]`:       {`test_thing.a["x"]`},
		`file.each["y"]`:       {`test_thing.a["y"]`},
		"file.value":           {`test_thing.a["x"]`, `test_thing.a["y"]`},
		"module.m.file.inside": {`test_thing.a["y"]`},
	} {
		if got := c.Resources[address]; got == nil || !slices.Equal(got.Dependencies, want) {
			t.Errorf("%s: got %+v, want %v", address, got, want)
		}
	}
}
