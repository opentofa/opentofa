// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

func TestMain(m *testing.M) { providertest.Main(m) }

const declared = `providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" {
  dir = "/objects"
}
`

// load writes files, given by path, next to the provider of the tests, and
// loads the directory.
func load(t *testing.T, files map[string]string) (*config.Config, hcl.Diagnostics) {
	t.Helper()
	dir := write(t, files)
	engine := plan.NewEngine(t.Context(), registry.NewInstalled(dir))
	t.Cleanup(engine.Close)
	return config.Load(dir, nil, engine)
}

// loadWith does it with an engine that watches what it is asked.
func loadWith(t *testing.T, with *recorder, files map[string]string) hcl.Diagnostics {
	t.Helper()
	dir := write(t, files)
	with.Engine = plan.NewEngine(t.Context(), registry.NewInstalled(dir))
	t.Cleanup(with.Close)
	_, diags := config.Load(dir, nil, with)
	return diags
}

// write puts files, and the provider of the tests, in a new directory.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	providertest.Link(t, dir)
	for path, text := range files {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResourceOfAProvider(t *testing.T) {
	c, diags := load(t, map[string]string{
		// The files are read in the order of their names: the provider is last.
		"a.hcl": `
host "me" { connection = "local" }
locals { ports = [80, 443] }
variable "key" {
  default   = 3
  sensitive = true
}
resource "test_thing" "a" {
  name = "a"
  dynamic "rule" {
    for_each = local.ports
    content { port = rule.value }
  }
}
resource "test_thing" "each" {
  for_each   = toset(["x", "y"])
  name       = "${each.key}-${test_thing.a.name}"
  size       = var.key
  depends_on = [file.f]
}
resource "file" "f" {
  host    = host.me
  path    = "/f"
  content = test_thing.a.secret
}
output "id" { value = test_thing.a.id }
`,
		"z.hcl": declared,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{"test_thing.a", "file.f", `test_thing.each["x"]`, `test_thing.each["y"]`}; !slices.Equal(c.Order, want) {
		t.Errorf("got %v, want %v", c.Order, want)
	}
	a := c.Resources["test_thing.a"]
	if a.Provider == nil || a.Provider.Name != "test" || a.Declared.GetAttr("rule").LengthInt() != 2 || !a.Declared.GetAttr("id").IsNull() {
		t.Errorf("got %#v", a.Declared)
	}
	if id := c.Outputs["id"].Value; id.IsKnown() {
		t.Errorf("got %#v, want an identifier that is not known", id)
	}
	if !config.IsSensitive(a.Value.GetAttr("secret")) || config.IsSensitive(a.Value.GetAttr("name")) || !config.IsSensitive(c.Resources["file.f"].Value) {
		t.Error("only the secret, and what uses it, are sensitive")
	}
	each := c.Resources[`test_thing.each["x"]`]
	if name, _ := each.Value.GetAttr("name").Unmark(); !name.RawEquals(cty.StringVal("x-a")) || !config.IsSensitive(each.Value.GetAttr("size")) {
		t.Errorf("got %#v", each.Value)
	}
	if want := []string{"file.f", "test_thing.a"}; !slices.Equal(each.Dependencies, want) {
		t.Errorf("got %v, want %v", each.Dependencies, want)
	}
}

func TestProviderOfAModule(t *testing.T) {
	const module = `
providers {
  test = { source = "../terraform-provider-test" }
}
resource "test_thing" "inside" { name = "inside" }
output "name" { value = test_thing.inside.name }
`
	c, diags := load(t, map[string]string{
		"main.hcl":          declared + `module "m" { source = "./module" }` + "\n",
		"module/module.hcl": module,
	})
	if diags.HasErrors() || !slices.Equal(c.Order, []string{"module.m.test_thing.inside"}) {
		t.Errorf("got %v and %v", c.Order, diags)
	}

	// A module can give its configuration to a provider that it does not use.
	c, diags = load(t, map[string]string{
		"main.hcl": strings.Replace(declared, `"/objects"`, "module.dir.path", 1) + `
module "dir" { source = "./dir" }
module "m" { source = "./module" }
`,
		"dir/dir.hcl": `output "path" { value = "/objects" }`, "module/module.hcl": module,
	})
	if diags.HasErrors() || len(c.Resources) != 1 {
		t.Errorf("got %v", diags)
	}
}

func TestProviderErrors(t *testing.T) {
	const thing = `resource "test_thing" "a" { name = "a" }` + "\n"
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"another source", `providers { test = { source = "/test" } }`, "which starts with ./ or ../", 1},
		{"no source", `providers { test = {} }`, "A provider needs a source.", 1},
		{"unknown argument", `providers { test = { source = "./x", from = "y" } }`, `no argument "from"`, 1},
		{"published and not installed", `providers { test = { source = "me/test", version = "~> 1.0" } }`, "me/test is not installed: run tofa init", 1},
		{"version of a program", `providers { test = { source = "./x", version = "1.0.0" } }`, "has no version to choose", 1},
		{"wrong version", `providers { test = { source = "me/test", version = "new" } }`, `"new" is not a version`, 1},
		{"version that is not a text", `providers { test = { source = "me/test", version = 3 } }`, "The version of a provider is a text.", 1},
		{"name", `providers { a_b = { source = "./x" } }`, "has no underscore", 1},
		{"program that is missing", `providers { none = { source = "./none" } }`, "Cannot start a provider", 1},
		{"declared twice", declared + `providers { test = { source = "./x" } }`, "The provider test is already declared", 7},
		{"configured twice", declared + "provider \"test\" { dir = \"x\" }", "is already declared", 7},
		{"not declared", `provider "test" { dir = "x" }`, `The provider "test" is not in a providers block.`, 1},
		{"no configuration", `providers { test = { source = "./terraform-provider-test" } }`, `"dir" is required`, 1},
		{"unknown type", declared + `resource "test_other" "a" {}`, "It has: test_thing.", 7},
		{"missing argument", declared + `resource "test_thing" "a" {}`, `"name" is required`, 7},
		{"host", declared + "resource \"test_thing\" \"a\" {\n  name = \"a\"\n  host = \"b\"\n}", `"host" is not expected here`, 9},
		{"what the provider refuses", declared + "resource \"test_thing\" \"a\" {\n  name = \"a\"\n  size = -1\n}", "size: A size is 0 or more.", 7},
		{"unknown attribute", declared + thing + `output "x" { value = test_thing.a.other }`, `"other"`, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			for _, diagnostic := range diags {
				if strings.Contains(diagnostic.Summary+": "+diagnostic.Detail, tt.want) {
					if diagnostic.Subject == nil || diagnostic.Subject.Start.Line != tt.line {
						t.Errorf("got the position %v, want the line %d", diagnostic.Subject, tt.line)
					}
					return
				}
			}
			t.Errorf("got %v, want an error with %q", diags, tt.want)
		})
	}
	_, diags := load(t, map[string]string{"main.hcl": `module "m" { source = "./module" }`, "module/m.hcl": strings.Replace(declared, "./", "../", 1)})
	if !strings.Contains(diags.Error(), "Provider configured in a module") {
		t.Errorf("got %v", diags)
	}
}

// TestAgain changes the files after they were read: the configuration that was
// planned is the one that is applied.
func TestAgain(t *testing.T) {
	configuration, diags := load(t, map[string]string{"main.hcl": "output \"a\" { value = file(\"text\") }\n", "text": "before"})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	dir := filepath.Dir(slices.Collect(maps.Keys(configuration.Files))[0])
	for path, text := range map[string]string{"text": "after", "main.hcl": "", "other.hcl": "output \"b\" { value = 1 }"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	again, diags := configuration.Again()
	if diags.HasErrors() || len(again.Outputs) != 1 || again.Outputs["a"].Value.AsString() != "before" {
		t.Errorf("got %v and %v", again.Outputs, diags)
	}
}

// TestProviderOfTheCurrentDirectory loads the configuration from its directory:
// its provider is not looked for in the PATH.
func TestProviderOfTheCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	providertest.Link(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(declared), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	engine := plan.NewEngine(t.Context(), registry.NewInstalled(dir))
	defer engine.Close()
	if _, diags := config.Load(".", nil, engine); diags.HasErrors() {
		t.Error(diags)
	}
}

func TestLifecycleOfAnObject(t *testing.T) {
	thing := func(list string) string {
		return declared + "resource \"test_thing\" \"a\" {\n  name = \"a\"\n  rule { port = 80 }\n  lifecycle { ignore_changes = " + list + " }\n}\n"
	}
	c, diags := load(t, map[string]string{"main.hcl": thing(`[size, rule[0].port]`)})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if keeps := c.Resources["test_thing.a"].Keeps; keeps.All || len(keeps.Paths) != 2 || provider.PathText(keeps.Paths[1]) != "rule[0].port" {
		t.Errorf("got %+v", keeps)
	}
	c, diags = load(t, map[string]string{"main.hcl": thing("[size, id]")})
	if diags.HasErrors() || len(diags) != 1 || !strings.Contains(diags[0].Detail, "Only the provider gives a value to id") {
		t.Errorf("got %v, want a warning", diags)
	}
	if len(c.Resources["test_thing.a"].Keeps.Paths) != 1 {
		t.Error("a computed attribute is ignored")
	}
	for list, want := range map[string]string{
		"[colour]":        `the resource has no argument "colour".`,
		"[count]":         `no argument "count"`,
		"[all]":           "without brackets",
		"[name.first]":    "name has no parts",
		"[rule[0].color]": `rule[0] has no argument "color"`,
		`[rule["a"]]`:     "number from 0",
	} {
		if _, diags := load(t, map[string]string{"main.hcl": thing(list)}); len(diags) != 1 || !strings.Contains(diags[0].Detail, want) || diags[0].Subject.Start.Line != 10 {
			t.Errorf("%s: got %v, want %q", list, diags, want)
		}
	}
}

func TestMatchesOfAnObject(t *testing.T) {
	thing := func(list string) string {
		return declared + "resource \"test_thing\" \"a\" {\n  name = \"a\"\n  lifecycle { ignore_matches = { " + list + " } }\n}\n"
	}
	c, diags := load(t, map[string]string{"main.hcl": thing(`name = ["#.*"]`)})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if erase := c.Resources["test_thing.a"].Keeps.Erase["name"]; erase == nil || erase("a#1") != "a" {
		t.Error("the expression is not used")
	}
	for list, want := range map[string]string{
		`colour = ["a"]`: `has no argument "colour"`,
		`size = ["1"]`:   `"size" is not a text: ignore_changes = [size]`,
		`rule = ["1"]`:   `"rule" is not a text`,
		`id = ["1"]`:     `Only the provider gives a value to "id"`,
	} {
		if _, diags := load(t, map[string]string{"main.hcl": thing(list)}); len(diags) != 1 || !strings.Contains(diags[0].Detail, want) || diags[0].Subject.Start.Line != 9 {
			t.Errorf("%s: got %v, want %q", list, diags, want)
		}
	}
}
