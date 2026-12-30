// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

const tunnelled = `providers {
  test = { source = "./terraform-provider-test" }
}
host "web" {
  for_each = { a = "192.0.2.1", b = "192.0.2.2" }
  address  = each.value
}
tunnel "api" {
  host    = host.web["b"]
  address = "127.0.0.1:${local.port}"
}
locals { port = 6443 }
provider "test" {
  dir = "${tunnel.api.host} ${tunnel.api.port}"
  api = tunnel.api.address
}
`

// opener is an engine that gives an address to the tunnels, and keeps what the
// provider gets.
type opener struct {
	*plan.Engine
	address string
	failure error
	asked   []string
	given   cty.Value
	source  *config.Source
}

func (o *opener) Tunnel(tunnel *config.Tunnel, host *config.Host, target string) (string, bool, error) {
	o.asked = append(o.asked, tunnel.Name+" "+host.Name+" "+target)
	return o.address, o.address != "", o.failure
}

func (o *opener) Configure(source *config.Source, value cty.Value) hcl.Diagnostics {
	o.source, o.given = source, value
	return nil
}

func loadTunnel(t *testing.T, text string, with *opener) hcl.Diagnostics {
	t.Helper()
	dir := t.TempDir()
	providertest.Link(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	with.Engine = plan.NewEngine(t.Context(), registry.NewInstalled(dir))
	t.Cleanup(with.Close)
	_, diags := config.Load(dir, nil, with)
	return diags
}

func TestTunnel(t *testing.T) {
	with := &opener{address: "127.0.0.1:40000"}
	if diags := loadTunnel(t, tunnelled, with); diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{`api web["b"] 127.0.0.1:6443`}; !slices.Equal(with.asked, want) {
		t.Errorf("got %q, want %q", with.asked, want)
	}
	want := cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal("127.0.0.1 40000"), "api": cty.StringVal("127.0.0.1:40000")})
	if !with.given.RawEquals(want) || !slices.Equal(with.source.Tunnels, []string{"api"}) {
		t.Errorf("got %#v and %q, want %#v", with.given, with.source.Tunnels, want)
	}
}

func TestTunnelNotKnown(t *testing.T) {
	tests := []struct {
		name, text string
		asked      int
	}{
		{"nothing is reached", tunnelled, 1},
		{"address of the host", strings.Replace(tunnelled, "address  = each.value", "address  = var.none", 1) + `variable "none" {}`, 1},
		{"target", strings.Replace(tunnelled, "port = 6443", "port = var.none", 1) + `variable "none" {}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			with := &opener{}
			if diags := loadTunnel(t, tt.text, with); diags.HasErrors() {
				t.Fatal(diags)
			}
			if with.given.GetAttr("api").IsKnown() || with.given.GetAttr("dir").IsKnown() || len(with.asked) != tt.asked {
				t.Errorf("got %#v after %q", with.given, with.asked)
			}
		})
	}
	// The engine that only checks opens none.
	if _, diags := load(t, map[string]string{"main.hcl": tunnelled}); diags.HasErrors() {
		t.Error(diags)
	}
}

// TestTunnelDependencies has what a provider manages come after what the tunnel
// needs.
func TestTunnelDependencies(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": tunnelled + `
host "me" { connection = "local" }
resource "command" "port" {
  host   = host.me
  create = "true"
}
tunnel "after" {
  host    = host.me
  address = "127.0.0.1:${command.port.create == "" ? 1 : 2}"
}
resource "test_thing" "a" { name = "a" }
`})
	// The provider does not use this tunnel.
	if diags.HasErrors() || len(c.Resources["test_thing.a"].Dependencies) != 0 {
		t.Errorf("got %v and %v", c.Resources["test_thing.a"], diags)
	}
	c, diags = load(t, map[string]string{"main.hcl": strings.Replace(tunnelled, "port = 6443", "port = command.port.create == \"\" ? 1 : 2", 1) + `
host "me" { connection = "local" }
resource "command" "port" {
  host   = host.me
  create = "true"
}
resource "test_thing" "a" { name = "a" }
`})
	if diags.HasErrors() || !slices.Equal(c.Resources["test_thing.a"].Dependencies, []string{"command.port"}) {
		t.Errorf("got %v and %v", c.Resources["test_thing.a"], diags)
	}
}

func TestTunnelErrors(t *testing.T) {
	const host = "host \"web\" { address = \"192.0.2.1\" }\n"
	block := func(through, address string) string {
		return host + "tunnel \"api\" {\n  host = " + through + "\n  address = " + address + "\n}\n"
	}
	fine := block("host.web", `"127.0.0.1:6443"`)
	const only = "Only a provider block can use tunnel.api"
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"no host", host + "tunnel \"api\" {\n  address = \"a:1\"\n}\n", `"host" is required`, 2},
		{"no address", host + "tunnel \"api\" {\n  host = host.web\n}\n", `"address" is required`, 2},
		{"several times", host + "tunnel \"api\" {\n  count = 2\n  host = host.web\n  address = \"a:1\"\n}\n", `"count" is not expected here`, 3},
		{"declared twice", fine + "tunnel \"api\" {\n  host = host.web\n  address = \"a:1\"\n}\n", "tunnel.api is already declared", 6},
		{"not a host", block(`"web"`, `"a:1"`), "This is a reference to a host", 3},
		{"unknown host", block("host.other", `"a:1"`), "host.other is not declared", 3},
		{"no port", block("host.web", `"127.0.0.1"`), "then a port", 4},
		{"port 0", block("host.web", `"127.0.0.1:0"`), "then a port", 4},
		{"name of a port", block("host.web", `"127.0.0.1:https"`), "then a port", 4},
		{"no name", block("host.web", `":6443"`), "then a port", 4},
		{"path", block("host.web", `"/run/api:1"`), "then a port", 4},
		{"option", block("host.web", `"-api:1"`), "then a port", 4},
		{"not an IPv6 address", block("host.web", `"[a:b]:1"`), "then a port", 4},
		{"null", block("host.web", "null"), "then a port", 4},
		{"sensitive", block("host.web", "var.a") + "variable \"a\" {\n  default = \"a:1\"\n  sensitive = true\n}\n", "Sensitive value", 4},
		{"output", fine + "output \"port\" { value = tunnel.api.port }\n", only, 6},
		{"local value", fine + "locals { port = tunnel.api.port }\n", only, 6},
		{"resource", fine + "resource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  content = tunnel.api.address\n}\n", only, 9},
		{"another tunnel", fine + "tunnel \"b\" {\n  host = host.web\n  address = tunnel.api.address\n}\n", only, 8},
		{"unknown tunnel", tunnelled + "provider \"other\" { dir = tunnel.none.host }\nproviders { other = { source = \"./terraform-provider-test\" } }\n", "tunnel.none is not declared", 17},
		{"dependency", fine + "resource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  depends_on = [tunnel.api]\n}\n", "Invalid dependency", 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, diags := load(t, map[string]string{"main.hcl": tt.text})
			if len(diags) != 1 || !strings.Contains(diags.Error(), tt.want) || diags[0].Subject == nil || diags[0].Subject.Start.Line != tt.line {
				t.Errorf("got %v, want %q at the line %d", diags, tt.want, tt.line)
			}
		})
	}
	_, diags := load(t, map[string]string{"main.hcl": `module "m" { source = "./module" }`, "module/m.hcl": fine})
	if !strings.Contains(diags[len(diags)-1].Summary, "Tunnel in a module") {
		t.Errorf("got %v", diags)
	}
	diags = loadTunnel(t, tunnelled, &opener{failure: errors.New("no port is free")})
	if !strings.Contains(diags.Error(), "Cannot open tunnel.api; no port is free.") {
		t.Errorf("got %v", diags)
	}
}

func TestTunnelTargets(t *testing.T) {
	for _, target := range []string{"[::1]:6443", "localhost:1", "api_1.example.org:65535"} {
		with := &opener{address: "127.0.0.1:1"}
		if diags := loadTunnel(t, strings.Replace(tunnelled, "127.0.0.1:${local.port}", target, 1), with); diags.HasErrors() || len(with.asked) != 1 {
			t.Errorf("%s: got %q and %v", target, with.asked, diags)
		}
	}
}
