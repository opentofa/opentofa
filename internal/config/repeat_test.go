// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	config, diags := Load(dir, nil, nil)
	if diags.HasErrors() {
		return config, diags
	}
	return config, nil
}

const loops = `
variable "web" {
  default = { b = "10.0.0.2", a = "10.0.0.1" }
}
host "web" {
  for_each = var.web
  address  = each.value
}
resource "package" "nginx" {
  for_each = var.web
  host     = host.web[each.key]
  name     = "nginx"
}
resource "file" "site" {
  for_each = var.web
  host     = host.web[each.key]
  path     = "/etc/${package.nginx[each.key].name}"
  content  = "${each.key} at ${host.web[each.key].address}"
}
resource "file" "part" {
  count      = 2
  host       = host.web["a"]
  path       = "/part${count.index}"
  depends_on = [file.site["b"]]
}
resource "file" "all" {
  host    = host.web["a"]
  content = join(",", file.part[*].path)
}
action "command" "reload" {
  for_each     = toset(["a", "b"])
  host         = host.web[each.value]
  triggered_by = [file.site[each.key], file.part]
}
`

func TestLoops(t *testing.T) {
	config, err := loadText(t, loops)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(config.Hosts)); !slices.Equal(got, []string{`web["a"]`, `web["b"]`}) {
		t.Errorf("got the hosts %v", got)
	}
	if got := config.Resources[`file.site["b"]`].Value.GetAttr("content").AsString(); got != "b at 10.0.0.2" {
		t.Errorf("got the content %q", got)
	}
	if got := config.Resources["file.all"].Value.GetAttr("content").AsString(); got != "/part0,/part1" {
		t.Errorf("got the content %q", got)
	}
	if got := config.Resources[`file.site["b"]`].HostName; got != `web["b"]` {
		t.Errorf("got the host %s", got)
	}
	// An instance only waits for the one it names.
	for address, want := range map[string][]string{
		`file.site["b"]`: {`package.nginx["b"]`},
		"file.part[1]":   {`file.site["b"]`},
		"file.all":       {"file.part[0]", "file.part[1]"},
	} {
		if got := config.Resources[address].Dependencies; !slices.Equal(got, want) {
			t.Errorf("%s: got the dependencies %v, want %v", address, got, want)
		}
	}
	want := []string{"file.part[0]", "file.part[1]", `file.site["a"]`}
	if got := config.Actions[`action.command.reload["a"]`].Triggers; !slices.Equal(got, want) {
		t.Errorf("got the triggers %v, want %v", got, want)
	}
	if len(config.Order) != 7 {
		t.Errorf("got the order %v, want 7 resources", config.Order)
	}
}

func TestEmptyLoops(t *testing.T) {
	config, err := loadText(t, "host \"a\" { address = \"a\" }\nresource \"file\" \"a\" {\n  count = 0\n  host = host.a\n}\n"+
		"resource \"file\" \"b\" {\n  for_each = {}\n  host = host.a\n  depends_on = [file.a]\n}\n")
	if err != nil || len(config.Resources) != 0 {
		t.Errorf("got %v (%v), want no resource", config.Resources, err)
	}
}

func TestLoopNotKnownYet(t *testing.T) {
	config, err := loadText(t, "variable \"web\" {}\nhost \"web\" {\n  for_each = var.web\n  address = each.value\n}\n"+
		"resource \"file\" \"a\" {\n  for_each = var.web\n  host = host.web[each.key]\n  path = each.key\n}\n"+
		"resource \"file\" \"b\" {\n  host = host.web[\"x\"]\n  path = file.a[\"x\"].path\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if one := config.Resources["file.a[?]"]; one == nil || one.HostName != "" || one.Value.GetAttr("path").IsKnown() {
		t.Errorf("got %+v, want one instance whose values are not known", one)
	}
}

func TestLoopErrors(t *testing.T) {
	const host = "host \"a\" { address = \"a\" }\nhost \"many\" {\n  count = 2\n  address = \"a${count.index}\"\n}\n"
	file := func(lines ...string) string {
		return host + "resource \"file\" \"x\" {\n  " + strings.Join(lines, "\n  ") + "\n}\n"
	}
	tests := []struct{ name, text, want string }{
		{"list", file("for_each = [\"a\"]", "host = host.a"), "toset turns a list"},
		{"set of numbers", file("for_each = toset([1])", "host = host.a"), "set of strings"},
		{"negative count", file("count = -1", "host = host.a"), "0 or more"},
		{"both", file("count = 1", "for_each = {}", "host = host.a"), "not both"},
		{"each outside", file("host = host.a", "path = each.key"), "a block that has for_each"},
		{"count in for_each", file("for_each = {}", "host = host.a", "path = count.index"), "a block that has count"},
		{"each in for_each", file("for_each = { a = each.key }", "host = host.a"), "a block that has for_each"},
		{"host without key", file("host = host.many"), "choose one with its key"},
		{"key that does not exist", file("host = host.many[2]"), "host.many[2] is not declared"},
		{"key of a single block", file("host = host.a[0]"), "declared once"},
		{"wrong key", file("host = host.many[\"x\"]"), "its key is a number"},
		{"cycle", file("count = length(file.x)", "host = host.a"), "file.x -> file.x"},
		{"sensitive keys", "variable \"s\" {\n  default = 1\n  sensitive = true\n}\n" + file("count = var.s", "host = host.a"), "cannot use a sensitive value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loadText(t, tt.text); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestErrorOfAnInstance(t *testing.T) {
	const inventory = "locals { machines = { \"1\" = \"a\", \"2\" = null } }\nhost \"m\" {\n  for_each = local.machines\n  address  = each.value\n}\n"
	_, err := loadText(t, inventory)
	if err == nil || !strings.Contains(err.Error(), `This is about the instance ["2"] of the block.`) {
		t.Errorf("got %v", err)
	}
	// A block that is declared once has no instance to name.
	if _, err = loadText(t, "host \"m\" { address = \"\" }\n"); err == nil || strings.Contains(err.Error(), "instance") {
		t.Errorf("got %v", err)
	}
}
