// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"slices"
	"testing"
)

// TestNeeds has declarations that come from a data source, or from what gives the
// instances of their block, without waiting for a change.
func TestNeeds(t *testing.T) {
	c, diags := load(t, map[string]string{
		"main.hcl": declared + `
host "me" { connection = "local" }
resource "test_thing" "a" { name = "a" }
data "test_thing" "d" { name = test_thing.a.name }
locals { name = "from ${data.test_thing.d.name}" }
host "far" { address = data.test_thing.d.name }
host "each" {
  for_each = toset([test_thing.a.name])
  address  = each.key
}
resource "file" "direct" {
  host    = host.me
  path    = "/direct"
  content = local.name
}
resource "file" "on_far" {
  host    = host.far
  path    = "/on_far"
  content = ""
}
resource "file" "counted" {
  count   = test_thing.a.name == "" ? 0 : 1
  host    = host.me
  path    = "/counted${count.index}"
  content = ""
}
resource "file" "on_each" {
  host    = host.each["a"]
  path    = "/on_each"
  content = ""
}
resource "file" "after" {
  host       = host.me
  path       = "/after"
  content    = ""
  depends_on = [file.direct]
}
action "command" "run" {
  host         = host.me
  command      = "echo ${local.name}"
  triggered_by = [module.m]
}
module "m" {
  source = "./module"
  count  = data.test_thing.d.name == "" ? 0 : 1
}
output "direct" { value = local.name }
output "module" { value = module.m[*].name }
output "alone" { value = host.me.connection }
`,
		"module/m.hcl": `
providers { test = { source = "../terraform-provider-test" } }
data "test_thing" "inside" { name = "inside" }
resource "test_thing" "made" { name = "made" }
output "name" { value = data.test_thing.inside.name }
`,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	const d = "data.test_thing.d"
	for address, want := range map[string]struct{ dependencies, needs []string }{
		"file.direct":                 {[]string{"test_thing.a"}, []string{d}},
		"file.on_far":                 {[]string{"test_thing.a"}, []string{d}},
		"file.counted[0]":             {nil, []string{"test_thing.a"}},
		"file.on_each":                {nil, []string{"test_thing.a"}},
		"file.after":                  {[]string{"file.direct"}, nil},
		"module.m[0].test_thing.made": {nil, []string{d, "test_thing.a"}},
	} {
		got := c.Resources[address]
		if got == nil {
			t.Fatalf("no %s", address)
		}
		if !slices.Equal(got.Dependencies, want.dependencies) || !slices.Equal(got.Needs, want.needs) {
			t.Errorf("%s: got %q and %q, want %q and %q", address, got.Dependencies, got.Needs, want.dependencies, want.needs)
		}
	}
	action := c.Actions["action.command.run"]
	if want := []string{"module.m[0].test_thing.made"}; !slices.Equal(action.Triggers, want) {
		t.Errorf("got the triggers %q, want the resources only, %q", action.Triggers, want)
	}
	if !slices.Contains(action.Needs, d) {
		t.Errorf("got %q for the action, want %s", action.Needs, d)
	}
	for name, want := range map[string][]string{
		"direct": {d, "test_thing.a"},
		"module": {d, "module.m[0].data.test_thing.inside", "module.m[0].test_thing.made", "test_thing.a"},
		"alone":  nil,
	} {
		if got := c.Outputs[name].Needs; !slices.Equal(got, want) {
			t.Errorf("output.%s: got %q, want %q", name, got, want)
		}
	}
}
