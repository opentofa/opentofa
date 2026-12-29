// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// indented returns a value as JSON that can be read.
func indented(t *testing.T, value any) string {
	t.Helper()
	text, err := json.MarshalIndent(value, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// sameJSON compares a value with JSON, whatever its spaces and the order of its
// members.
func sameJSON(t *testing.T, got any, want string) {
	t.Helper()
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	var actual any
	if err := json.Unmarshal([]byte(indented(t, got)), &actual); err != nil {
		t.Fatal(err)
	}
	if a, b := indented(t, actual), indented(t, expected); a != b {
		t.Errorf("got %s\nwant %s", a, b)
	}
}

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	text := `# SPDX-License-Identifier: MIT

# Serves a site.

variable "ports" {
  description = "The ports."
  type        = list(number)
  default     = [80, 443]
}
variable "nothing" { default = null }
variable "name" {
  type = string
  validation {
    condition     = var.name != ""
    error_message = "A name."
  }
}
variable "password" {
  type      = object({ a = optional(string, "hidden") })
  default   = { a = "hidden" }
  sensitive = true
  validation { condition = var.password.a != "hidden" }
}
locals {
  motd = "${var.name} hidden"
}
host "web" {
  for_each = toset(["a"])
  address  = "${each.key}.${var.name}"
}
providers {
  test = { source = "org/test", version = "~> 1.0" }
  other = { source = "./other" }
}
provider "test" {
  token = "hidden"
  api   = tunnel.api.address
}
tunnel "api" {
  host    = host.web["a"]
  address = "127.0.0.1:1"
}
remote_state "network" { source = "../network" }
data "test_thing" "a" { name = "a" }
resource "test_thing" "b" {
  secret = "hidden"
  name   = data.test_thing.a.name
  rule { port = var.ports[0] }
  dynamic "rule" {
    for_each = var.ports
    content {
      port  = rule.value
      label = local.motd
    }
  }
  dynamic "zone" {
    for_each = [1]
    iterator = one
    content { port = one.value }
  }
  lifecycle { ignore_changes = [name.first] }
}
resource "file" "motd" {
  host       = host.web["a"]
  path       = "/etc/motd"
  content    = [for one in var.ports : "${one}${local.motd}"][0]
  depends_on = [module.inner]
}
action "command" "reload" {
  host         = host.web["a"]
  command      = "hidden"
  triggered_by = [file.motd]
}
module "inner" {
  source  = "./inner"
  version = remote_state.network.version
}
output "url" {
  description = "The address."
  value       = "http://${var.name}"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, diags := Describe(dir)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	sameJSON(t, got, `{
  "description": "Serves a site.",
  "variables": {
    "ports": {"description": "The ports.", "type": "list(number)", "required": false, "default": [80, 443], "sensitive": false},
    "nothing": {"type": "any", "required": false, "default": null, "sensitive": false},
    "name": {"type": "string", "required": true, "sensitive": false, "validations": [{"message": "A name."}]},
    "password": {"type": "object({ a = optional(string, ...) })", "required": false, "sensitive": true, "validations": [{}]}
  },
  "locals": {"motd": {"references": ["var.name"]}},
  "outputs": {"url": {"description": "The address.", "sensitive": false, "references": ["var.name"]}},
  "hosts": {"web": {"arguments": {"for_each": {"references": []}, "address": {"references": ["var.name"]}}}},
  "tunnels": {"api": {"arguments": {"host": {"references": ["host.web"]}, "address": {"references": []}}}},
  "remote_states": ["network"],
  "providers": {
    "test": {"source": "org/test", "version": "~> 1.0", "arguments": {"token": {"references": []}, "api": {"references": ["tunnel.api"]}}},
    "other": {"source": "./other", "arguments": {}}
  },
  "data": {"data.test_thing.a": {"type": "test_thing", "provider": "test", "arguments": {"name": {"references": []}}}},
  "resources": {
    "test_thing.b": {"type": "test_thing", "provider": "test", "arguments": {
      "secret": {"references": []},
      "name": {"references": ["data.test_thing.a"]},
      "rule": {"references": ["local.motd", "var.ports"]},
      "zone": {"references": []}
    }},
    "file.motd": {"type": "file", "arguments": {
      "host": {"references": ["host.web"]},
      "path": {"references": []},
      "content": {"references": ["local.motd", "var.ports"]},
      "depends_on": {"references": ["module.inner"]}
    }}
  },
  "actions": {"action.command.reload": {"type": "command", "arguments": {
    "host": {"references": ["host.web"]}, "command": {"references": []}, "triggered_by": {"references": ["file.motd"]}
  }}},
  "modules": {"inner": {"source": "./inner", "arguments": {"version": {"references": ["remote_state.network"]}}}}
}`)
	if text := indented(t, got); strings.Contains(text, "hidden") {
		t.Errorf("got a literal that may be a secret in %s", text)
	}
}

func TestDescribeMistake(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte("locals {\n  a = \n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, files, diags := Describe(dir); got != nil || len(files) != 1 || !diags.HasErrors() {
		t.Errorf("got %v, %d files and %v, want an error with its source", got, len(files), diags)
	}
}

// TestDescribeModules describes an evaluated configuration, whose files are gone.
func TestDescribeModules(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"main.hcl": `
host "me" { connection = "local" }
module "a" {
  source = "./a"
  count  = 2
  host   = host.me
  text   = "a${count.index}"
}
`,
		"a/main.hcl": `
variable "host" { type = host }
variable "text" {}
resource "file" "a" {
  host    = var.host
  path    = "/${var.text}"
  content = ""
}
module "again" {
  source = "../a"
  count  = 0
  host   = var.host
  text   = ""
}
`,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configuration, diags := Load(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	got, err := configuration.Describe()
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, got.Modules, `{"a": {"source": "./a",
  "arguments": {"count": {"references": []}, "host": {"references": ["host.me"]}, "text": {"references": []}},
  "module": {
    "variables": {"host": {"type": "host", "required": true, "sensitive": false}, "text": {"type": "any", "required": true, "sensitive": false}},
    "resources": {"file.a": {"type": "file", "arguments": {"host": {"references": ["var.host"]}, "path": {"references": ["var.text"]}, "content": {"references": []}}}},
    "modules": {"again": {"source": "../a", "arguments": {"count": {"references": []}, "host": {"references": ["var.host"]}, "text": {"references": []}}}}
  }}}`)
}
