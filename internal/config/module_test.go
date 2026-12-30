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

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// loadTree writes files, given by path, and loads the directory main.
func loadTree(t *testing.T, files map[string]string) (*Config, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	for path, text := range files {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Load(filepath.Join(dir, "main"), nil, nil)
}

const site = `
variable "host" { type = host }
variable "port" {
  type    = number
  default = 80
}
variable "text" { default = "none" }
resource "package" "nginx" {
  host = var.host
  name = "nginx"
}
resource "file" "site" {
  host       = var.host
  path       = "/site"
  content    = "${file("static")} ${var.port} ${var.text}"
  depends_on = [package.nginx]
}
action "service_reload" "nginx" {
  host         = var.host
  name         = "nginx"
  triggered_by = [file.site]
}
output "url" { value = "http://${var.host.address}:${var.port}/" }
`

const sites = `
host "web" {
  for_each = { a = "10.0.0.1", b = "10.0.0.2" }
  address  = each.value
}
resource "file" "first" {
  host = host.web["a"]
  path = "/first"
}
resource "file" "text" {
  host = host.web["a"]
  path = "/text"
}
module "site" {
  for_each   = host.web
  source     = "../site"
  host       = host.web[each.key]
  port       = each.key == "a" ? "8080" : null
  text       = file.text.path
  depends_on = [file.first]
}
resource "file" "list" {
  host    = host.web["b"]
  path    = "/list"
  content = module.site["a"].url
}
resource "file" "last" {
  host       = host.web["b"]
  path       = "/last"
  depends_on = [module.site]
}
action "command" "test" {
  host         = host.web["b"]
  triggered_by = [module.site["b"]]
}
output "urls" { value = [for one in module.site : one.url] }
`

func TestModules(t *testing.T) {
	config, diags := loadTree(t, map[string]string{"main/main.hcl": sites, "site/main.hcl": site, "site/static": "static"})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	const a, b = `module.site["a"].`, `module.site["b"].`
	for address, want := range map[string]struct {
		host         string
		dependencies []string
	}{
		"file.text":         {`web["a"]`, nil},
		a + "package.nginx": {`web["a"]`, []string{"file.first"}},
		b + "file.site":     {`web["b"]`, []string{"file.first", "file.text", b + "package.nginx"}},
		"file.list":         {`web["b"]`, []string{"file.first", "file.text", a + "file.site", a + "package.nginx"}},
		"file.last":         {`web["b"]`, []string{"file.first", "file.text", a + "file.site", a + "package.nginx", b + "file.site", b + "package.nginx"}},
	} {
		got := config.Resources[address]
		if got == nil {
			t.Errorf("%s: not declared, in %v", address, slices.Sorted(maps.Keys(config.Resources)))
			continue
		}
		if got.Address() != address || got.HostName != want.host || !slices.Equal(got.Dependencies, want.dependencies) {
			t.Errorf("%s: got %s on %s after %v, want it on %s after %v", address, got.Address(), got.HostName, got.Dependencies, want.host, want.dependencies)
		}
	}
	if len(config.Resources) != 8 || len(config.Order) != 8 {
		t.Errorf("got %d resources and %d in order, want 8", len(config.Resources), len(config.Order))
	}
	for i, address := range config.Order {
		for _, before := range config.Resources[address].Dependencies {
			if j := slices.Index(config.Order, before); j < 0 || j > i {
				t.Errorf("%s comes before %s", address, before)
			}
		}
	}
	for address, content := range map[string]string{a: "static 8080 /text", b: "static 80 /text"} {
		if got := config.Resources[address+"file.site"].Value.GetAttr("content").AsString(); got != content {
			t.Errorf("%s: got %q, want %q", address, got, content)
		}
	}
	for address, want := range map[string][]string{
		b + "action.service_reload.nginx": {b + "file.site"},
		"action.command.test":             {"file.first", "file.text", b + "file.site", b + "package.nginx"},
	} {
		if got := config.Actions[address]; got == nil || got.Address() != address || !slices.Equal(got.Triggers, want) {
			t.Errorf("%s: got %+v, want it after %v", address, got, want)
		}
	}
	want := cty.TupleVal([]cty.Value{cty.StringVal("http://10.0.0.1:8080/"), cty.StringVal("http://10.0.0.2:80/")})
	if got := config.Outputs["urls"].Value; !got.RawEquals(want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestModuleInAModule(t *testing.T) {
	config, diags := loadTree(t, map[string]string{
		"main/main.hcl": "host \"a\" { connection = \"local\" }\nmodule \"outer\" {\n source = \"./outer\"\n target = host.a\n}\n" +
			"output \"path\" { value = module.outer.path }\n",
		"main/outer/main.hcl": "variable \"target\" { type = host }\nmodule \"inner\" {\n count = 2\n source = \"../../inner\"\n host = var.target\n index = count.index\n}\n" +
			"output \"path\" { value = module.inner[1].path }\n",
		"inner/main.hcl": "variable \"host\" { type = host }\nvariable \"index\" {}\nresource \"file\" \"a\" {\n host = var.host\n path = \"/${var.index}\"\n}\n" +
			"output \"path\" { value = file.a.path }\n",
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := config.Resources["module.outer.module.inner[1].file.a"]; got == nil || got.HostName != "a" {
		t.Errorf("got %+v, want it on a", got)
	}
	if got := config.Outputs["path"].Value; !got.RawEquals(cty.StringVal("/1")) {
		t.Errorf("got %#v, want /1", got)
	}
}

func TestModuleKeepsSecrets(t *testing.T) {
	files := map[string]string{
		"main/main.hcl": "module \"a\" { source = \"../a\" }\noutput \"a\" { value = module.a.token }\n",
		"a/main.hcl":    "output \"token\" {\n value = \"abc\"\n sensitive = true\n}\n",
	}
	_, diags := loadTree(t, files)
	wantError(t, diags, "needs sensitive = true", 2)

	files["main/main.hcl"] = "variable \"token\" {\n default = \"abc\"\n sensitive = true\n}\nmodule \"a\" {\n source = \"../a\"\n token = var.token\n}\n"
	files["a/main.hcl"] = "variable \"token\" { type = string }\noutput \"token\" { value = var.token }\n"
	_, diags = loadTree(t, files)
	wantError(t, diags, "needs sensitive = true", 2)
}

func TestModuleWithoutItsInstances(t *testing.T) {
	config, diags := loadTree(t, map[string]string{
		"main/main.hcl": "variable \"web\" {}\nhost \"a\" { address = \"a\" }\nmodule \"site\" {\n for_each = var.web\n source = \"../site\"\n host = host.a\n}\n",
		"site/main.hcl": site, "site/static": "",
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := config.Resources["module.site[?].file.site"]; got == nil || !got.Undetermined {
		t.Errorf("got %+v, want a resource whose instances are not known", got)
	}
}

func TestModuleErrors(t *testing.T) {
	const head = "host \"a\" { connection = \"local\" }\nmodule \"m\" {\n"
	tests := []struct{ name, main, module, want string }{
		{"no directory", "source = \"../none\"", "", "Cannot read the configuration directory"},
		{"absolute path", "source = \"/m\"", "", "starts with ./ or ../"},
		{"variable path", "source = local.m", "", "Variables not allowed"},
		{"no source", "", "", "\"source\" is required"},
		{"unknown argument", "source = \"../m\"\n b = 1", "variable \"a\" { default = 1 }", "Its variables are: a."},
		{"missing argument", "source = \"../m\"", "variable \"a\" {}", "variable \"a\""},
		{"wrong type", "source = \"../m\"\n a = \"b\"", "variable \"a\" { type = number }", "a number is required"},
		{"value for a host", "source = \"../m\"\n a = \"10.0.0.1\"", "variable \"a\" { type = host }", "reference to a host"},
		{"unknown host", "source = \"../m\"\n a = host.b", "variable \"a\" { type = host }", "host.b is not declared"},
		{"default host", "source = \"../m\"", "variable \"a\" {\n type = host\n default = \"b\"\n}", "no default"},
		{"host in a module", "source = \"../m\"", "host \"b\" { address = \"b\" }", "does not choose its hosts"},
		{"wrong variable as a host", "source = \"../m\"\n a = \"b\"", "variable \"a\" {}\nresource \"file\" \"a\" { host = var.a }", "whose type is host"},
		{"host of the caller", "source = \"../m\"", "resource \"file\" \"a\" { host = host.a }", "host.a is not declared"},
		{"itself", "source = \"../m\"", "module \"m\" { source = \"../m\" }", "calls itself"},
		{"the caller", "source = \"../m\"", "module \"m\" { source = \"../main\" }", "calls itself"},
		{"unknown output", "source = \"../m\"\n}\noutput \"a\" {\n value = module.m.b", "", "Unsupported attribute"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := loadTree(t, map[string]string{"main/main.hcl": head + tt.main + "\n}\n", "m/main.hcl": tt.module})
			wantError(t, diags, tt.want, 0)
			if diags[0].Subject == nil {
				t.Error("the error has no position")
			}
		})
	}
	_, diags := loadTree(t, map[string]string{"main/main.hcl": "variable \"a\" { type = host }\n"})
	wantError(t, diags, "declare a host block", 1)
}

func TestModuleErrorNamesItsFile(t *testing.T) {
	config, diags := loadTree(t, map[string]string{"main/main.hcl": "module \"m\" { source = \"../m\" }\n", "m/a.hcl": "\noutput \"a\" { value = local.b }\n"})
	wantError(t, diags, "local.b is not declared", 2)
	if name := diags[0].Subject.Filename; !strings.HasSuffix(name, filepath.Join("m", "a.hcl")) || config.Files[name] == nil {
		t.Errorf("got %s, want the file of the module and its source", name)
	}
}
