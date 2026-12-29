// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/graph"
)

// drawn returns the nodes of a drawing by ID.
func drawn(group *graph.Group) map[string]*graph.Node {
	all := map[string]*graph.Node{}
	for _, node := range group.Nodes {
		all[node.ID] = node
	}
	for _, inner := range group.Groups {
		maps.Copy(all, drawn(inner))
	}
	return all
}

const drawnSite = `
variable "host" { type = host }
variable "text" {}
providers {
  test = { source = "../terraform-provider-test" }
}
resource "file" "page" {
  host    = var.host
  path    = "/page"
  content = var.text
}
resource "file" "alone" {
  host    = var.host
  path    = "/alone"
  content = ""
}
resource "test_thing" "inside" { name = "inside" }
action "command" "reload" {
  host         = var.host
  command      = "true"
  triggered_by = [file.page]
}
output "path" { value = file.page.path }
`

const drawnMain = `
variable "names" { default = ["x", "y\"\\N"] }
variable "secret" {
  default   = "hunter2"
  sensitive = true
}
locals {
  all  = toset(var.names)
  text = "${test_thing.first.id} ${var.secret}"
}
providers {
  test = { source = "./terraform-provider-test" }
}
host "me" { connection = "local" }
host "web" {
  for_each = local.all
  address  = each.key
}
tunnel "api" {
  host    = host.web["x"]
  address = "127.0.0.1:6443"
}
provider "test" {
  dir = "/objects"
  api = tunnel.api.address
}
resource "test_thing" "first" { name = "first" }
data "test_thing" "found" {
  name = test_thing.first.name
}
resource "file" "text" {
  for_each = local.all
  host     = host.web[each.key]
  path     = "/text"
  content  = local.text
}
resource "file" "found" {
  count   = 2
  host    = host.me
  path    = "/found${count.index}"
  content = data.test_thing.found.id
}
module "site" {
  for_each   = local.all
  source     = "./site"
  host       = host.web[each.key]
  text       = file.text[each.key].path
  depends_on = [file.found[0]]
}
resource "file" "last" {
  host    = host.me
  path    = "/last"
  content = module.site["x"].path
}
`

func TestDraw(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": drawnMain, "site/main.hcl": drawnSite})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	nodes := drawn(c.Draw())
	const x, y = `["x"]`, `["y\"\\N"]`
	want := map[string][]string{
		"host.me":               nil,
		"host.web" + x:          nil,
		"host.web" + y:          nil,
		"tunnel.api":            {"host.web" + x},
		"provider test":         {"tunnel.api"},
		"test_thing.first":      {"provider test"},
		"file.text" + x:         {"host.web" + x, "test_thing.first"},
		"file.text" + y:         {"host.web" + y, "test_thing.first"},
		"file.found[0]":         {"data.test_thing.found", "host.me"},
		"file.found[1]":         {"data.test_thing.found", "host.me"},
		"file.last":             {"host.me", "module.site" + x},
		"module.site" + x:       {"module.site" + x + ".action.command.reload", "module.site" + x + ".file.alone", "module.site" + x + ".test_thing.inside"},
		"module.site" + y:       {"module.site" + y + ".action.command.reload", "module.site" + y + ".file.alone", "module.site" + y + ".test_thing.inside"},
		"data.test_thing.found": {"provider test", "test_thing.first"},
	}
	for _, suffix := range []string{x, y} {
		prefix := "module.site" + suffix + "."
		want[prefix+"file.page"] = []string{"file.found[0]", "file.text" + suffix, "host.web" + suffix}
		want[prefix+"file.alone"] = []string{"file.found[0]", "host.web" + suffix}
		want[prefix+"test_thing.inside"] = []string{"file.found[0]", "provider test"}
		want[prefix+"action.command.reload"] = []string{"host.web" + suffix, prefix + "file.page"}
	}
	for id, node := range nodes {
		after := slices.Compact(slices.Sorted(slices.Values(node.After)))
		if expected, ok := want[id]; !ok || !slices.Equal(after, expected) {
			t.Errorf("%s: got %q, want %q", id, after, expected)
		}
	}
	if len(nodes) != len(want) {
		t.Errorf("got %d nodes, want %d", len(nodes), len(want))
	}
	sameOrder(t, c, nodes)

	var out strings.Builder
	if err := c.Draw().Draw(&out); err != nil || strings.Contains(out.String(), "hunter2") {
		t.Errorf("got %v, or a secret in:\n%s", err, out.String())
	}
}

// sameOrder checks that the drawing has each resource come after those that the
// plan and the state have it depend on, and after no other one.
func sameOrder(t *testing.T, c *config.Config, nodes map[string]*graph.Node) {
	t.Helper()
	resources := map[string][]string{}
	for address, resource := range c.Resources {
		resources[address] = resource.Dependencies
	}
	for address, action := range c.Actions {
		resources[address] = action.Dependencies
	}
	var reach func(id string, next func(string) []string, found map[string]bool)
	reach = func(id string, next func(string) []string, found map[string]bool) {
		for _, before := range next(id) {
			if !found[before] {
				found[before] = true
				reach(before, next, found)
			}
		}
	}
	for address := range resources {
		planned, shown := map[string]bool{}, map[string]bool{}
		reach(address, func(id string) []string { return resources[id] }, planned)
		reach(address, func(id string) []string { return nodes[id].After }, shown)
		maps.DeleteFunc(shown, func(id string, _ bool) bool { _, ok := c.Resources[id]; return !ok })
		maps.DeleteFunc(planned, func(id string, _ bool) bool { _, ok := c.Resources[id]; return !ok })
		if !maps.Equal(planned, shown) {
			t.Errorf("%s: the drawing has it after %v, and the plan after %v", address, slices.Sorted(maps.Keys(shown)), slices.Sorted(maps.Keys(planned)))
		}
	}
}

// TestDrawLoopOverHosts has loops over hosts, one of which needs a resource: each
// instance has an arrow to its host only, and to what the loop needs.
func TestDrawLoopOverHosts(t *testing.T) {
	const loop = `
resource "file" "a" {
  for_each = %s
  host     = %s[each.key]
  path     = "/a"
  content  = ""
}
`
	c, diags := load(t, map[string]string{
		"main.hcl": declared + `
resource "test_thing" "address" { name = "address" }
host "web" {
  for_each = { x = "10.0.0.1", y = test_thing.address.id }
  address  = each.value
}
locals { hosts = host.web }
module "in" {
  source = "./in"
  hosts  = local.hosts
  on     = host.web["x"]
}
` + fmt.Sprintf(loop, "local.hosts", "host.web"),
		"in/main.hcl": `
variable "hosts" {}
variable "on" { type = host }
` + strings.Replace(fmt.Sprintf(loop, "var.hosts", "var.on"), "var.on[each.key]", "var.on", 1),
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	nodes := drawn(c.Draw())
	for id, want := range map[string][]string{
		`file.a["x"]`:           {`host.web["x"]`, "test_thing.address"},
		`file.a["y"]`:           {`host.web["y"]`, "test_thing.address"},
		`module.in.file.a["y"]`: {`host.web["x"]`, "test_thing.address"},
	} {
		if nodes[id] == nil {
			t.Fatalf("got no %s in %v", id, slices.Sorted(maps.Keys(nodes)))
		}
		if got := slices.Compact(slices.Sorted(slices.Values(nodes[id].After))); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
}

func TestDrawWithoutValues(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": `
variable "names" {}
host "web" {
  for_each = var.names
  address  = each.value
}
resource "file" "a" {
  for_each = var.names
  host     = host.web[each.key]
  path     = "/a"
  content  = remote_state.other.text
}
remote_state "other" { source = "./other" }
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	nodes := drawn(c.Draw())
	if node := nodes["file.a[?]"]; node == nil || !slices.Equal(node.After, []string{"remote_state.other", "host.web[?]"}) {
		t.Errorf("got %v in %v", node, slices.Sorted(maps.Keys(nodes)))
	}
}

// TestDrawNoSensitiveKey has a sensitive value name instances, whose addresses are
// drawn: it is refused, without being shown.
func TestDrawNoSensitiveKey(t *testing.T) {
	for _, value := range []string{"toset([var.key])", "{ (var.key) = 1 }"} {
		_, diags := load(t, map[string]string{"main.hcl": `
variable "key" {
  default   = "hunter2"
  sensitive = true
}
host "me" { connection = "local" }
resource "file" "a" {
  for_each = ` + value + `
  host     = host.me
  path     = "/a"
  content  = ""
}
`})
		if !diags.HasErrors() || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("%s: got %v", value, diags)
		}
	}
}
