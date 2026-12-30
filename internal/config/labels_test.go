// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestLabels(t *testing.T) {
	tests := []struct {
		name, value string
		want        map[string]string
		incomplete  bool
		wantError   string
	}{
		{"some", `{ role = "web", site = "paris" }`, map[string]string{"role": "web", "site": "paris"}, false, ""},
		{"other types", `{ rack = 4, spare = true }`, map[string]string{"rack": "4", "spare": "true"}, false, ""},
		{"empty value", `{ role = "" }`, map[string]string{"role": ""}, false, ""},
		{"none", "{}", nil, false, ""},
		{"null", "null", nil, false, ""},
		{"one not known", `{ role = var.role, site = "paris" }`, map[string]string{"site": "paris"}, true, ""},
		{"not known", "var.labels", nil, true, ""},
		{"null value", `{ role = null }`, nil, false, "has no value"},
		{"name with an equals sign", `{ "a=b" = "c" }`, nil, false, "has no ="},
		{"empty name", `{ "" = "c" }`, nil, false, "not empty"},
		{"text", `"web"`, nil, false, "does not have the expected type"},
		{"sensitive", "{ role = var.secret }", nil, false, "cannot use a sensitive value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config, diags := load(t, map[string]string{"main.hcl": "host \"web\" {\n  address = \"a\"\n  labels = " + tt.value + "\n}\n" +
				"variable \"role\" {}\nvariable \"labels\" {}\nvariable \"secret\" {\n  default = \"x\"\n  sensitive = true\n}\n"})
			if tt.wantError != "" {
				wantError(t, diags, tt.wantError, 3)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if got, complete := config.Hosts["web"].Labels(); !maps.Equal(got, tt.want) || complete == tt.incomplete {
				t.Errorf("got %v, complete: %t", got, complete)
			}
		})
	}
}

// TestLabelsInTheConfiguration reads the labels of a host, that a module gets too.
func TestLabelsInTheConfiguration(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": `
host "web" {
  for_each = { a = "paris", b = "rome" }
  address  = each.key
  labels   = { site = each.value }
}
host "bare" { address = "c" }
output "site" { value = host.web["b"].labels.site }
output "sites" { value = distinct([for one in host.web : one.labels.site]) }
output "none" { value = lookup(host.bare.labels, "site", "nowhere") }
`})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for name, want := range map[string]cty.Value{"site": cty.StringVal("rome"), "none": cty.StringVal("nowhere")} {
		if got := config.Outputs[name].Value; !got.RawEquals(want) {
			t.Errorf("%s: got %#v, want %#v", name, got, want)
		}
	}
	if got := config.Outputs["sites"].Value.LengthInt(); got != 2 {
		t.Errorf("got %d sites", got)
	}
}

// TestLabelsOfADisposableMachine keeps the labels of the host whose place a machine takes.
func TestLabelsOfADisposableMachine(t *testing.T) {
	tests := "host \"web\" {\n  address = \"192.0.2.10\"\n  labels = { role = \"db\" }\n}\nrun \"a\" {\n  apply = true\n  variables { host = host.web }\n}\n"
	module := strings.Replace(testedModule, "${var.server}", "${var.host.labels.role}", 1)
	_, config, diags := loadTest(t, module, tests, map[string]Machine{"web": {Address: "node1"}})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := config.Resources["file.a"].Value.GetAttr("content"); !got.RawEquals(cty.StringVal("node1 db")) {
		t.Errorf("got %#v", got)
	}
}
