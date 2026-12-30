// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// loadTest loads the first test of a configuration for machines.
func loadTest(t *testing.T, configuration, tests string, machines map[string]Machine) (*Test, *Config, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, TestDirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{"main.hcl": configuration, filepath.Join(TestDirectory, "a.hcl"): tests} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, diags := LoadTests(dir)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	one := loaded.List[0]
	config, diags := one.Load(nil, machines)
	return one, config, diags
}

const testedModule = `
variable "host" { type = host }
variable "server" { default = "" }
resource "file" "a" {
  host    = var.host
  path    = "/a"
  content = "${var.host.address} ${var.server}"
}
`

func TestLoadForMachines(t *testing.T) {
	const tests = `
host "web" {
  address = "192.0.2.10"
  user    = "example"
  port    = 1
}
host "unused" { address = "192.0.2.11" }
run "a" {
  apply = true
  variables {
    host   = host.web
    server = host.web.address
  }
  assert { condition = file.a.content == "node1 node1" }
}
`
	one, config, diags := loadTest(t, testedModule, tests, map[string]Machine{"web": {Address: "node1", Port: 2222}})
	if diags.HasErrors() || !one.Applied() {
		t.Fatalf("got %v and applied %t", diags, one.Applied())
	}
	again, diags := config.Again()
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for _, got := range []*Config{config, again} {
		host := got.Hosts[got.Resources["file.a"].HostName]
		want := cty.ObjectVal(map[string]cty.Value{"connection": cty.StringVal("ssh"), "address": cty.StringVal("node1"), "user": cty.NullVal(cty.String), "port": cty.NumberIntVal(2222), "host_key": cty.NullVal(cty.List(cty.String)), "labels": cty.MapValEmpty(cty.String), "start_timeout": cty.NullVal(cty.Number)})
		if host == nil || !host.Value.RawEquals(want) {
			t.Errorf("got the host %#v, want %#v", host, want)
		}
		if diags := one.Judge(got); diags.HasErrors() {
			t.Error(diags)
		}
	}

	for _, machines := range []map[string]Machine{nil, {}, {"other": {Address: "node1"}}} {
		_, _, diags = loadTest(t, testedModule, tests, machines)
		wantError(t, diags, "-machine 'web=ADDRESS'", 2)
	}
}

// TestLoadMovesTheHostsOfTheConfiguration checks that the addresses that the
// configuration itself has are never used, even the one of this computer.
func TestLoadMovesTheHostsOfTheConfiguration(t *testing.T) {
	const main = "host \"web\" {\n for_each = toset([\"a\", \"b\"])\n address = each.key\n}\nhost \"me\" { connection = \"local\" }\n"
	const tests = "run \"a\" { apply = true }\n"
	machines := map[string]Machine{`web["a"]`: {Address: "node1", User: "lab"}, `web["b"]`: {Address: "node2"}}
	_, _, diags := loadTest(t, main, tests, machines)
	wantError(t, diags, "host.me is", 5)
	machines["me"] = Machine{Address: "node3"}
	_, config, diags := loadTest(t, main, tests, machines)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for name, want := range machines {
		value := config.Hosts[name].Value
		if got := value.GetAttr("address").AsString(); got != want.Address || value.GetAttr("connection").AsString() != ConnectionSSH {
			t.Errorf("host.%s: got %#v, want it at %s", name, value, want.Address)
		}
	}
	delete(machines, `web["b"]`)
	_, _, diags = loadTest(t, main, tests, machines)
	wantError(t, diags, `web["b"]`, 1)
}

func TestApplyOfATest(t *testing.T) {
	for text, want := range map[string]string{
		"run \"a\" { apply = \"abc\" }\n":                          "bool",
		"run \"a\" { apply = null }\n":                             "true or false",
		"run \"a\" {\n apply = true\n expect_error = \"abc\"\n}\n": "not both",
	} {
		if _, diags := runTests(t, "", text); !diags.HasErrors() || !strings.Contains(diags.Error(), want) {
			t.Errorf("%s: got %v, want %q", text, diags, want)
		}
	}
	// Without a machine, it is a test like the others.
	results, diags := runTests(t, testedModule, "host \"web\" { address = \"a\" }\nrun \"a\" {\n apply = true\n variables { host = host.web }\n assert { condition = file.a.content == \"b\" }\n}\n")
	if diags.HasErrors() || !strings.Contains(results["a"], "Assertion failed") {
		t.Errorf("got %q and %v, want the assertion to be checked", results["a"], diags)
	}
}
