// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
)

func TestReadRequirements(t *testing.T) {
	dir := t.TempDir()
	for path, text := range map[string]string{
		"main.hcl":  "providers {\n  random = { source = \"hashicorp/random\", version = \"~> 3.7\" }\n  own = { source = \"./own\" }\n}\nmodule \"m\" {\n  source = \"./m\"\n  key = var.unknown\n}",
		"m/m.hcl":   "providers { random = { source = \"hashicorp/random\" } }\nmodule \"back\" { source = \"../\" }\nmodule \"n\" { source = \"../n\" }",
		"n/n.hcl":   `providers { tls = { source = "example.com/org/tls", version = "4.0.0" } }`,
		"other.txt": "",
	} {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	required, diags := config.ReadRequirements(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	var got []string
	for _, one := range required.List {
		got = append(got, strings.TrimPrefix(one.From, dir)+" "+one.Address.Short()+" "+one.Constraint.String())
	}
	want := []string{"/main.hcl:2,3-9 hashicorp/random ~> 3.7", "/m/m.hcl:1,13-19 hashicorp/random ", "/n/n.hcl:1,13-16 example.com/org/tls 4.0.0"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	if err := os.RemoveAll(filepath.Join(dir, "n")); err != nil {
		t.Fatal(err)
	}
	if _, diags := config.ReadRequirements(dir, nil, nil); !diags.HasErrors() || diags[0].Subject == nil || filepath.Base(diags[0].Subject.Filename) != "m.hcl" {
		t.Errorf("got %v, want an error at the call of the module", diags)
	}
}

// The name of a provider of GitHub is the one of its repository, or the one that the
// configuration gives it.
func TestProvidersOfGitHub(t *testing.T) {
	dir := t.TempDir()
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`providers {
  demo   = { source = "github.com/Org/tofu-demo", version = "~> 1.0" }
  google = { source = "github.com/org/terraform-provider-google-beta" }
}
trust "github.com/org" { keys = ["./org.asc"] }
`)
	required, diags := config.ReadRequirements(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	var got []string
	for _, one := range required.List {
		got = append(got, one.Address.String()+" "+one.Address.Type)
	}
	if want := []string{"github.com/org/tofu-demo//demo demo", "github.com/org/terraform-provider-google-beta google-beta"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(required.Trusted) != 1 || required.Trusted[0].Name != "github.com/org" {
		t.Errorf("got %+v, want the keys of the organisation", required.Trusted)
	}
	write(`providers { Demo = { source = "github.com/org/tofu-demo" } }`)
	if _, diags := config.ReadRequirements(dir, nil, nil); !diags.HasErrors() || !strings.Contains(diags.Error(), "cannot be the name of a provider") {
		t.Errorf("got %v, want an invalid name", diags)
	}
}
