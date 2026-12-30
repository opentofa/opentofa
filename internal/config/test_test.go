// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
)

// runTests runs the tests of a configuration and returns the failures by name.
func runTests(t *testing.T, configuration, tests string) (map[string]string, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, TestDirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{"main.hcl": configuration, filepath.Join(TestDirectory, "a.hcl"): tests, "static": "static"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, diags := LoadTests(dir)
	if diags.HasErrors() {
		return nil, diags
	}
	results := map[string]string{}
	for _, one := range loaded.List {
		var texts []string
		for _, diagnostic := range one.Run(nil, func(*Config) hcl.Diagnostics { return nil }) {
			texts = append(texts, diagnostic.Summary+": "+diagnostic.Detail)
			if diagnostic.Subject == nil || loaded.Files[diagnostic.Subject.Filename] == nil {
				t.Errorf("%s: no source for %v", one.Name, diagnostic)
			}
		}
		results[one.Name] = strings.Join(texts, "\n")
	}
	return results, nil
}

const testHosts = `
host "web" { address = "10.0.0.1" }
variables {
  host = host.web
  text = "none"
}
`

func TestTests(t *testing.T) {
	const secret = `
variable "password" {
  default   = "hunter2"
  sensitive = true
}
`
	results, diags := runTests(t, site+secret, testHosts+`
run "default" {
  assert { condition = strcontains(file.site.content, "static 80 none") }
  assert { condition = output.url == "http://10.0.0.1:80/" && var.host.address == "10.0.0.1" }
}
run "values" {
  variables {
    port = 8080
    text = "bye"
  }
  assert { condition = file.site.content == "static 8080 bye" }
}
run "false" {
  assert {
    condition     = var.port == 81 || file.site.path == "/other"
    error_message = "Port ${var.port}."
  }
  assert { condition = var.password == "abc" }
}
run "unknown_name" {
  assert { condition = file.other.path == "" }
}
run "unknown_output" {
  assert { condition = output.other == "" }
}
run "not_a_condition" {
  assert { condition = null }
}
run "wrong_value" {
  variables { port = "abc" }
}
run "expected" {
  variables { port = "abc" }
  expect_error = "a number is required"
}
run "other_error" {
  variables { port = "abc" }
  expect_error = "xyz"
}
run "no_error" {
  expect_error = "xyz"
}
run "unknown_variable" {
  variables { size = 1 }
}
run "unknown_host" {
  variables { host = host.other }
}
`)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for name, want := range map[string]string{
		"default":          "",
		"values":           "",
		"expected":         "",
		"false":            "Assertion failed: Port 80.\nvar.port is 80\nfile.site.path is \"/site\"\nAssertion failed: The condition is false.\nvar.password is (sensitive value)",
		"unknown_name":     "Unknown reference: file.other is not declared.",
		"not_a_condition":  "Invalid value: A condition is true or false.",
		"no_error":         "Error not found: The configuration must have an error with \"xyz\". It has none.",
		"unknown_host":     "Unknown reference: host.other is not declared.",
		"unknown_variable": "Unsupported argument: The module has no variable \"size\". Its variables are: host, password, port, text.",
	} {
		if got := results[name]; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"unknown_output": "Unsupported attribute",
		"wrong_value":    "a number is required",
		"other_error":    "It has others.\nInvalid value",
	} {
		if got := results[name]; !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q in it", name, got, want)
		}
	}
	if len(results) != 12 {
		t.Errorf("got %d results, want 12", len(results))
	}
}

func TestTestsOfAConfigurationWithHosts(t *testing.T) {
	const main = "host \"web\" {\n for_each = toset([\"a\", \"b\"])\n address = each.key\n}\nresource \"file\" \"a\" {\n for_each = host.web\n host = host.web[each.key]\n path = each.value.address\n}\n"
	results, diags := runTests(t, main, "run \"all\" {\n assert { condition = file.a[\"b\"].path == \"b\" }\n assert { condition = length(keys(host.web)) == 2 }\n}\n")
	if diags.HasErrors() || results["all"] != "" {
		t.Errorf("got %q and %v, want no error", results["all"], diags)
	}
	const module = "variable \"host\" { type = host }\nhost \"web\" { address = \"b\" }\n"
	results, diags = runTests(t, module, "host \"web\" { address = \"a\" }\nrun \"both\" {\n variables { host = host.web }\n}\n")
	if diags.HasErrors() || !strings.Contains(results["both"], "host.web is already declared") {
		t.Errorf("got %q and %v, want a host declared twice", results["both"], diags)
	}
}

func TestTestErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		text, want string
		line       int
	}{
		"no run":          {"host \"a\" { address = \"a\" }\n", "have no run block", 0},
		"same name":       {"run \"a\" {}\nrun \"a\" {}\n", "run.a is already declared", 2},
		"same value":      {"variables { a = 1 }\nvariables { a = 2 }\nrun \"a\" {}\n", "a is already declared", 2},
		"no condition":    {"run \"a\" {\n assert {}\n}\n", "\"condition\" is required", 2},
		"error and value": {"run \"a\" {\n assert { condition = true }\n expect_error = \"a\"\n}\n", "not both", 3},
		"empty error":     {"run \"a\" { expect_error = \"\" }\n", "cannot be empty", 1},
		"wrong name":      {"run \"a b\" {}\n", "Invalid name", 1},
		"resource":        {"resource \"file\" \"a\" {}\n", "Unsupported block type", 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := runTests(t, "", tt.text)
			wantError(t, diags, tt.want, tt.line)
		})
	}
	_, diags := LoadTests(t.TempDir())
	wantError(t, diags, "Cannot read", 0)
}
