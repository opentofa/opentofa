// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"slices"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestResolve(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": `
variable "domain" {
  default = "example.org"
}

variable "user" {
  type = string
}

locals {
  names = [for n in ["www", "api"] : "${n}.${local.zone}"]
  zone  = "lab.${var.domain}"
}

host "web1" {
  address = local.names[0]
  user    = var.user
}

resource "file" "site" {
  host    = host.web1
  path    = "/etc/site"
  content = "on ${host.web1.address}"
}

resource "service" "site" {
  host       = host.web1
  depends_on = [file.site]
  config     = file.site.path
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	host := config.Hosts["web1"].Value
	if got := host.GetAttr("address"); !got.RawEquals(cty.StringVal("www.lab.example.org")) {
		t.Errorf("address: got %#v", got)
	}
	if got := host.GetAttr("user"); !got.RawEquals(cty.UnknownVal(cty.String)) {
		t.Errorf("user: got %#v, want an unknown string", got)
	}
	if got := host.GetAttr("port"); !got.IsNull() {
		t.Errorf("port: got %#v, want null", got)
	}
	if got := config.Resources["file.site"].Value.GetAttr("content"); !got.RawEquals(cty.StringVal("on www.lab.example.org")) {
		t.Errorf("content: got %#v", got)
	}
	if got := config.Resources["service.site"].Value.GetAttr("config"); !got.RawEquals(cty.StringVal("/etc/site")) {
		t.Errorf("config: got %#v", got)
	}
}

func TestResolveOrder(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": `
host "me" { connection = "local" }

locals {
  path = file.b.path
}

resource "file" "a" {
  host = host.me
  path = "${local.path}.bak"
}

resource "file" "b" {
  host = host.me
  path = "/etc/b"
}
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{"file.b", "file.a"}; !slices.Equal(config.Order, want) {
		t.Errorf("order: got %v, want %v", config.Order, want)
	}
	a := config.Resources["file.a"]
	if a.HostName != "me" || !slices.Equal(a.Dependencies, []string{"file.b"}) {
		t.Errorf("file.a: got host %q and dependencies %v", a.HostName, a.Dependencies)
	}
}

func TestResolveLocalHost(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": `host "me" { connection = "local" }`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := config.Hosts["me"].Value.GetAttr("connection"); !got.RawEquals(cty.StringVal(ConnectionLocal)) {
		t.Errorf("connection: got %#v", got)
	}
}

func TestResolveErrors(t *testing.T) {
	const host = `host "web1" { address = "10.0.0.11" }` + "\n"
	resource := func(argument string) string {
		return host + "resource \"file\" \"a\" {\n  host = host.web1\n  " + argument + "\n}\n"
	}
	tests := []struct {
		name string
		text string
		want string
		line int
	}{
		{"unknown host", "resource \"file\" \"a\" {\n  host = host.web2\n}\n", "host.web2 is not declared", 2},
		{"host by name", "resource \"file\" \"a\" {\n  host = \"web1\"\n}\n", "Invalid host", 2},
		{"unknown variable", resource("path = var.path"), "var.path is not declared", 4},
		{"unknown resource", resource("path = file.b.path"), "file.b is not declared", 4},
		{"unknown attribute", resource("path = host.web1.name"), "Unsupported attribute", 4},
		{"bare name", resource("path = motd"), "Invalid reference", 4},
		{"function", resource(`path = nope("a")`), "Call to unknown function", 4},
		{"unknown dependency", resource("depends_on = [file.b]"), "file.b is not declared", 4},
		{"dependency on a host", resource("depends_on = [host.web1]"), "Invalid dependency", 4},
		{"dependency on a call", resource("depends_on = [length([])]"), "Invalid dependency", 4},
		{"dependency on a text", resource("depends_on = [\"file.motd\"]"), "Invalid dependency", 4},
		{"dependency on itself", resource("depends_on = [file.a]"), "file.a -> file.a", 2},
		{"cycle", "locals {\n  a = local.b\n  b = local.a\n}\n", "local.a -> local.b -> local.a", 2},
		{"unknown connection", `host "web1" { connection = "telnet" }`, `"ssh" or "local"`, 1},
		{"empty address", `host "web1" { address = "" }`, "cannot be empty", 1},
		{"port out of range", "host \"web1\" {\n  address = \"a\"\n  port = 70000\n}\n", "from 1 to 65535", 3},
		{"port that is not a number", "host \"web1\" {\n  address = \"a\"\n  port = \"ssh\"\n}\n", "a number is required", 3},
		{"mistake reported once", "locals {\n  a = 1 + \"x\"\n  b = local.a\n  c = local.b\n}\n", "Invalid operand", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			wantError(t, diags, tt.want, tt.line)
		})
	}
}
