// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"testing"
)

func fleetWith(repetition, lifecycle string) string {
	return "variable \"some\" {\n  default = \"5%\"\n}\nvariable \"none\" { type = number }\nvariable \"secret\" {\n  default = 1\n  sensitive = true\n}\n" +
		"host \"m\" {\n  " + repetition + "\n  address = \"a\"\n  " + lifecycle + "\n}\n"
}

func TestMaxRemoved(t *testing.T) {
	for _, tt := range []struct {
		name, repetition, setting string
		want                      MaxRemoved
	}{
		{"number", "count = 2", "2", MaxRemoved{Number: 2, Known: true}},
		{"none", "count = 2", "0", MaxRemoved{Known: true}},
		{"share", "count = 2", `"10%"`, MaxRemoved{Percent: 10, Known: true}},
		{"variable", "count = 2", "var.some", MaxRemoved{Percent: 5, Known: true}},
		{"no host left", "for_each = {}", "var.some", MaxRemoved{Percent: 5, Known: true}},
		{"not known", "count = 2", "var.none", MaxRemoved{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config, diags := load(t, map[string]string{"main.hcl": fleetWith(tt.repetition, "lifecycle { max_removed = "+tt.setting+" }")})
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			got, ok := config.MaxRemoved["m"]
			got.Range = tt.want.Range
			if !ok || got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	config, diags := load(t, map[string]string{"main.hcl": fleetWith("count = 1", "lifecycle {}")})
	if diags.HasErrors() || len(config.MaxRemoved) > 0 {
		t.Errorf("got %v and %v", config.MaxRemoved, diags)
	}
}

func TestMaxRemovedErrors(t *testing.T) {
	const wrong = `a number of hosts, such as 2, or a share of them, from "0%" to "100%"`
	for _, tt := range []struct{ name, repetition, lifecycle, want string }{
		{"a text", "count = 1", `lifecycle { max_removed = "some" }`, wrong},
		{"null", "count = 1", "lifecycle { max_removed = null }", wrong},
		{"below zero", "count = 1", "lifecycle { max_removed = -1 }", wrong},
		{"a fraction", "count = 1", "lifecycle { max_removed = 0.5 }", wrong},
		{"more than all", "count = 1", `lifecycle { max_removed = "101%" }`, wrong},
		{"a list", "count = 1", "lifecycle { max_removed = [1] }", "string required"},
		{"a wrong one without any host", "count = 0", `lifecycle { max_removed = "some" }`, wrong},
		{"a sensitive one", "count = 1", "lifecycle { max_removed = var.secret }", "cannot use a sensitive value"},
		{"the key", "for_each = { a = 1 }", "lifecycle { max_removed = each.value }", "it cannot use each"},
		{"the index", "count = 1", "lifecycle { max_removed = count.index }", "it cannot use count"},
		{"a single host", "", "lifecycle { max_removed = 1 }", "This host is declared once"},
		{"another setting", "count = 1", "lifecycle { prevent_destroy = true }", "The lifecycle of a host only has max_removed, not prevent_destroy."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := load(t, map[string]string{"main.hcl": fleetWith(tt.repetition, tt.lifecycle)})
			wantError(t, diags, tt.want, 12)
		})
	}
	_, diags := load(t, map[string]string{"main.hcl": fleetWith("count = 1", "lifecycle {}\n  lifecycle {}")})
	wantError(t, diags, "The lifecycle of this host is already declared", 13)
}
