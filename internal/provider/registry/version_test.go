// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"testing"
)

func TestParseAddress(t *testing.T) {
	tests := []struct{ text, whole, short string }{
		{"hashicorp/random", "registry.opentofu.org/hashicorp/random", "hashicorp/random"},
		{"HashiCorp/Random", "registry.opentofu.org/hashicorp/random", "hashicorp/random"},
		{"registry.example.com:8443/org/a-name", "registry.example.com:8443/org/a-name", "registry.example.com:8443/org/a-name"},
	}
	for _, tt := range tests {
		address, err := ParseAddress(tt.text)
		if err != nil || address.String() != tt.whole || address.Short() != tt.short {
			t.Errorf("%s: got %q, %q and %v", tt.text, address, address.Short(), err)
		}
	}
	for _, text := range []string{"", "random", "/random", "a/b/c/d", "../../x", "host/../x", "a/..", "a/b c", "https://host/a/b", "a/b\n"} {
		if address, err := ParseAddress(text); err == nil {
			t.Errorf("%q: got %v, want an error", text, address)
		}
	}
}

func TestNewest(t *testing.T) {
	versions := []string{"3.7.2", "3.10.0", "4.0.0-beta1", "3.7.1", "2.0.0", "4.0.0-beta2", "../5.0.0", "v6.0.0", "7"}
	tests := []struct {
		name        string
		constraints []string
		want        string
	}{
		{"none", nil, "3.10.0"},
		{"exact", []string{"3.7.1"}, "3.7.1"},
		{"minor versions", []string{"~> 3.7"}, "3.10.0"},
		{"patches", []string{"~> 3.7.0"}, "3.7.2"},
		{"several", []string{">= 2.0.0, < 3.10", "!= 3.7.2"}, "3.7.1"},
		{"nothing fits", []string{"~> 3.7", "2.0.0"}, ""},
		{"before a release, exactly", []string{"4.0.0-beta1"}, "4.0.0-beta1"},
		{"before a release, at least", []string{">= 4.0.0-beta1"}, "4.0.0-beta2"},
		{"before a release, not asked for", []string{">= 3.10, != 1.0.0"}, "3.10.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var constraints []Constraint
			for _, text := range tt.constraints {
				constraint, err := ParseConstraint(text)
				if err != nil {
					t.Fatal(err)
				}
				constraints = append(constraints, constraint)
			}
			got := Newest(versions, constraints)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			for _, constraint := range constraints {
				if got != "" && !constraint.Allows(got) {
					t.Errorf("%s does not allow %s", constraint, got)
				}
			}
		})
	}
	if _, err := ParseConstraint("newest"); err == nil {
		t.Error("want an error for a constraint that is not one")
	}
}
