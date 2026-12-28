// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import "testing"

func TestDecodeHostsAndResources(t *testing.T) {
	config, diags := load(t, map[string]string{
		"hosts.hcl": `
host "web1" {
  address = "10.0.0.11"
  user    = "deploy"
  port    = 2222
}
`,
		"motd.hcl": `
resource "file" "motd" {
  host    = host.web1
  path    = "/etc/motd"
  content = "hello"
}
`,
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if _, ok := config.Hosts["web1"]; !ok || len(config.Hosts) != 1 {
		t.Errorf("hosts: got %v, want web1", config.Hosts)
	}
	resource, ok := config.Resources["file.motd"]
	if !ok {
		t.Fatalf("resources: got %v, want file.motd", config.Resources)
	}
	if resource.Host == nil || resource.DependsOn != nil {
		t.Errorf("host: got %v, depends_on: got %v", resource.Host, resource.DependsOn)
	}
	if _, ok := resource.Attributes["host"]; ok || len(resource.Attributes) != 2 {
		t.Errorf("attributes: got %v, want path and content", resource.Attributes)
	}
}

func TestDecodeErrors(t *testing.T) {
	const host = `host "web1" { address = "10.0.0.11" }` + "\n"
	tests := []struct {
		name string
		text string
		want string
		line int
	}{
		{"unknown block", "\nterraform {}\n", "Unsupported block type", 2},
		{"attribute at the root", "a = 1\n", "Unsupported argument", 1},
		{"host without address", "host \"web1\" {}\n", `"address" is required`, 1},
		{"unknown host argument", "host \"web1\" {\n  address = \"a\"\n  color = 1\n}\n", "Unsupported argument", 3},
		{"duplicate host", host + host, "host.web1 is already declared at", 2},
		{"invalid name", `host "1 web" { address = "a" }`, "Invalid name", 1},
		{"resource without name", `resource "file" {}`, "Missing name for resource", 1},
		{"resource without host", `resource "file" "a" {}`, `"host" is required`, 1},
		{"block in a resource", "resource \"file\" \"a\" {\n  host = host.web1\n  sub {}\n}\n", "Blocks are not allowed here", 3},
		{"reserved type", `resource "host" "a" { host = host.web1 }`, "Reserved resource type", 1},
		{"duplicate resource", "resource \"file\" \"a\" { host = 1 }\nresource \"file\" \"a\" { host = 1 }\n", "file.a is already declared at", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			wantError(t, diags, tt.want, tt.line)
		})
	}
}
