// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

// stackOf writes a stack next to the configuration of its units.
func stackOf(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"unit/main.hcl": "variable \"x\" { default = \"\" }\n", "bucket/main.hcl": "state \"s3\" {\n  bucket = \"abc\"\n  path = \"p\"\n  region = \"r\"\n}\n", "live/stack.hcl": text} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "live")
}

func TestReadStack(t *testing.T) {
	dir := stackOf(t, `locals {
  full = "${local.env}-1"
  env  = "prod"
}
state "s3" {
  bucket = "states"
  path   = "prod"
  region = "eu-west-3"
}
unit "a" {
  source = "../unit"
  inputs = { x = "${local.full} ${unit.b.id}", y = unit.b.token }
}
unit "b" {
  source     = "../unit"
  depends_on = [unit.c]
}
unit "c" { source = "../unit" }
`)
	stack, diags := ReadStack(dir)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if want := []string{"c", "b", "a"}; !slices.Equal(stack.Order, want) {
		t.Errorf("got the order %v, want %v", stack.Order, want)
	}
	if stack.Backend == nil || stack.Backend.Path != "prod" {
		t.Errorf("got the backend %+v", stack.Backend)
	}
	inputs, diags := stack.Inputs(stack.Units["a"], map[string]map[string]RemoteOutput{"b": {
		"id": {Value: cty.StringVal("42")}, "token": {Value: cty.StringVal("hunter2"), Sensitive: true},
	}})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if got := inputs["x"].Value; !got.RawEquals(cty.StringVal("prod-1 42")) {
		t.Errorf("got %#v", got)
	}
	if !IsSensitive(inputs["y"].Value) {
		t.Error("a sensitive output is no longer sensitive")
	}
	if inputs, diags := stack.Inputs(stack.Units["c"], nil); len(inputs) > 0 || diags.HasErrors() {
		t.Errorf("got %v and %v, want nothing", inputs, diags)
	}
	if ordinary, diags := ReadStack(filepath.Join(dir, "..", "unit")); ordinary != nil || diags != nil {
		t.Errorf("got %v and %v, want no stack", ordinary, diags)
	}
}

func TestStackInClear(t *testing.T) {
	const unit = "unit \"c\" { source = \"../unit\" }\n"
	for text, want := range map[string]bool{"": false, "state \"local\" {}\n": false, "state \"local\" { encrypted = false }\n": true} {
		stack, diags := ReadStack(stackOf(t, text+unit))
		if diags.HasErrors() || stack.Clear != want || stack.Backend != nil {
			t.Errorf("%q: got %+v and %v, want it in clear: %v", text, stack, diags, want)
		}
	}
	dir := stackOf(t, unit)
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "unit", "state.hcl"), []byte("state \"local\" {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, diags := ReadStack(dir); !strings.Contains(diags.Error(), "has a state block") {
		t.Errorf("got %v, want a refusal of the block of the unit", diags)
	}
}

func TestStackMistakes(t *testing.T) {
	const c = "unit \"c\" { source = \"../unit\" }\n"
	tests := []struct{ name, text, want string }{
		{"resource", c + "host \"h\" { connection = \"local\" }\n", "Unsupported block type"},
		{"twice", c + c, "already declared"},
		{"cycle", "unit \"a\" {\n  source = \"../unit\"\n  depends_on = [unit.b]\n}\nunit \"b\" {\n  source = \"../unit\"\n  inputs = { x = unit.a.y }\n}\n", "a -> b -> a"},
		{"unknown unit", "unit \"a\" {\n  source = \"../unit\"\n  inputs = { x = unit.z.y }\n}\n", "unit.z is not declared"},
		{"unknown reference", "unit \"a\" {\n  source = \"../unit\"\n  inputs = { x = var.y }\n}\n", "use local.NAME"},
		{"dependency", "unit \"a\" {\n  source = \"../unit\"\n  depends_on = [\"b\"]\n}\n", "list of units"},
		{"source", "unit \"a\" { source = \"unit\" }\n", "The source of a unit"},
		{"name", "unit \"../a\" { source = \"../unit\" }\n", "The name of a unit"},
		{"local cycle", c + "locals {\n  a = local.b\n  b = local.a\n}\n", "dependency cycle"},
		{"local of a unit", c + "locals { a = unit.c.x }\n", "only use other locals"},
		{"state of the unit", "unit \"a\" { source = \"../bucket\" }\n", "has a state block"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := ReadStack(stackOf(t, tt.text))
			if !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("got %v, want %q", diags, tt.want)
			}
		})
	}
	stack, diags := ReadStack(stackOf(t, "unit \"a\" {\n  source = \"../unit\"\n  inputs = \"x\"\n}\n"))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if _, diags := stack.Inputs(stack.Units["a"], nil); !strings.Contains(diags.Error(), "variables of the unit by name") {
		t.Errorf("got %v", diags)
	}
}

// TestReadsOfAUnit tells which outputs a unit takes from the others.
func TestReadsOfAUnit(t *testing.T) {
	for _, tt := range []struct {
		name, arguments string
		names           []string
		all             bool
	}{
		{"named outputs", `inputs = { a = unit.a.x, b = "${unit.a.list[0]} ${unit.a.x}" }`, []string{"list", "x"}, false},
		{"all the outputs", `inputs = { a = unit.a }`, []string{""}, true},
		{"an index", `inputs = { a = unit.a["x"] }`, []string{""}, true},
		{"only the order", `depends_on = [unit.a]`, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stack, diags := ReadStack(stackOf(t, "unit \"a\" { source = \"../unit\" }\nunit \"b\" {\n  source = \"../unit\"\n  "+tt.arguments+"\n}\n"))
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			unit := stack.Units["b"]
			if names, all := unit.Reads("a"); !slices.Equal(names, tt.names) || all != tt.all || !slices.Equal(unit.Dependencies, []string{"a"}) {
				t.Errorf("got %q, all: %t, after %q", names, all, unit.Dependencies)
			}
		})
	}
}
