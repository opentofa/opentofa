// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
)

const onMachine = `providers {
  test = { source = "./terraform-provider-test" }
}
host "web" {
  for_each = { a = "192.0.2.1", b = "192.0.2.2" }
  address  = each.value
}
locals { root = true }
provider "test" {
  run_on     = host.web["b"]
  privileged = local.root
  dir        = host.web["b"].address
}
`

func TestRunOn(t *testing.T) {
	with := &opener{}
	if diags := loadTunnel(t, onMachine, with); diags.HasErrors() {
		t.Fatal(diags)
	}
	want := cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal("192.0.2.2"), "api": cty.NullVal(cty.String)})
	if on := with.source.RunOn; !with.given.RawEquals(want) || on == nil || on.Host.Name != `web["b"]` || !on.Privileged.RawEquals(cty.True) {
		t.Errorf("got %#v and %+v, want %#v", with.given, on, want)
	}

	for name, tt := range map[string]struct {
		old, new string
		check    func(*config.RunOn) bool
	}{
		"this computer":      {"run_on     = host.web[\"b\"]\n  privileged = local.root", "", func(on *config.RunOn) bool { return on == nil }},
		"not privileged":     {"privileged = local.root", "", func(on *config.RunOn) bool { return on.Privileged.RawEquals(cty.False) }},
		"no privilege":       {"root = true", "root = null", func(on *config.RunOn) bool { return on.Privileged.RawEquals(cty.False) }},
		"unknown privilege":  {"root = true", "root = var.none", func(on *config.RunOn) bool { return !on.Privileged.IsKnown() }},
		"unknown host":       {`host.web["b"]`, "host.web[var.none]", func(on *config.RunOn) bool { return on.Host == nil }},
		"address of nowhere": {`b = "192.0.2.2"`, "b = var.none", func(on *config.RunOn) bool { return !on.Host.Value.GetAttr("address").IsKnown() }},
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(onMachine, tt.old, tt.new, 1)
			if strings.Contains(text, "var.none") {
				text += "variable \"none\" {}\n"
			}
			with := &opener{}
			if diags := loadTunnel(t, text, with); diags.HasErrors() {
				t.Fatal(diags)
			}
			if !tt.check(with.source.RunOn) {
				t.Errorf("got %+v", with.source.RunOn)
			}
		})
	}
}

// TestRunOnDependencies has what a provider manages come after what its machine
// needs.
func TestRunOnDependencies(t *testing.T) {
	c, diags := load(t, map[string]string{"main.hcl": strings.NewReplacer("= each.value", "= command.address.name", "root = true", "root = command.root.name == \"a\"", "dir        = host.web[\"b\"].address", "dir = \"/tmp\"").Replace(onMachine) + `
host "me" { connection = "local" }
resource "command" "address" {
  host   = host.me
  name   = "a"
  create = "true"
}
resource "command" "root" {
  host   = host.me
  name   = "a"
  create = "true"
}
resource "test_thing" "a" { name = "a" }
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got, want := c.Resources["test_thing.a"].Dependencies, []string{"command.address", "command.root"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestInvalidRunOn(t *testing.T) {
	for name, tt := range map[string]struct{ old, new, want string }{
		"not a host":       {`run_on     = host.web["b"]`, `run_on = "web"`, "This is a reference to a host"},
		"a value":          {`run_on     = host.web["b"]`, `run_on = host.web["b"].address`, "This is a reference to a host"},
		"undeclared":       {`run_on     = host.web["b"]`, `run_on = host.db`, "host.db is not declared"},
		"all the hosts":    {`run_on     = host.web["b"]`, `run_on = host.web`, "choose one with its key"},
		"no instance":      {`run_on     = host.web["b"]`, `run_on = host.web["c"]`, `host.web["c"] is not declared`},
		"not a boolean":    {"root = true", `root = "maybe"`, "bool is required"},
		"sensitive":        {"root = true }", "root = var.hidden }\nvariable \"hidden\" {\n  default = true\n  sensitive = true\n}", "Sensitive value"},
		"without a host":   {`run_on     = host.web["b"]`, "", `An argument named "privileged" is not expected here`},
		"tunnel":           {`dir        = host.web["b"].address`, "dir = tunnel.api.address\n}\ntunnel \"api\" {\n  host = host.web[\"a\"]\n  address = \"127.0.0.1:1\"", "give it the address as this machine sees it"},
		"unknown argument": {"privileged =", "root =", `An argument named "root" is not expected here`},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": strings.Replace(onMachine, tt.old, tt.new, 1)})
			if !diags.HasErrors() || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %v, want %q", diags, tt.want)
			}
		})
	}
}

// other is an engine whose provider has arguments with the names of tofa.
type other struct {
	*opener
	names []string
}

func (o other) Provider(*config.Source) (*provider.Provider, error) {
	schema := &provider.Schema{Block: provider.Block{Attributes: map[string]*provider.Attribute{}}}
	for _, name := range o.names {
		schema.Attributes[name] = &provider.Attribute{Type: cty.DynamicPseudoType, Optional: true}
	}
	return &provider.Provider{Config: schema}, nil
}

// TestRunOnOfTheProvider keeps to a provider the arguments that it already has.
func TestRunOnOfTheProvider(t *testing.T) {
	text := "providers {\n  test = { source = \"./test\" }\n}\nhost \"web\" { address = \"web\" }\nprovider \"test\" {\n  run_on = host.web\n  privileged = \"mine\"\n}\n"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{{"run_on", "privileged"}, {"privileged"}} {
		with := other{&opener{}, names}
		if _, diags := config.Load(dir, nil, with); diags.HasErrors() {
			t.Fatal(diags)
		}
		if (with.source.RunOn == nil) != (len(names) == 2) || !with.given.GetAttr("privileged").RawEquals(cty.StringVal("mine")) || with.given.Type().HasAttribute("run_on") != (len(names) == 2) {
			t.Errorf("%q: got %+v and %#v", names, with.source.RunOn, with.given)
		}
	}
}

func TestRequirementsOnMachines(t *testing.T) {
	dir := t.TempDir()
	text := "providers {\n  here = { source = \"org/here\" }\n  there = { source = \"org/there\" }\n}\nprovider \"here\" {}\nprovider \"there\" { run_on = host.web }\nhost \"web\" { address = \"web\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	required, diags := config.ReadRequirements(dir, nil, nil)
	if diags.HasErrors() || len(required.List) != 2 || required.List[0].OnMachine || !required.List[1].OnMachine {
		t.Errorf("got %+v and %v", required.List, diags)
	}
}
