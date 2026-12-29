// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestFunctions(t *testing.T) {
	tests := []struct{ name, expr, want, wantError string }{
		{"file", "file(\"motd\")", "hello", ""},
		{"missing file", "file(\"none\")", "", "no such file"},
		{"binary file", "file(\"binary\")", "", "not a text file"},
		{"template", "templatefile(\"motd.tpl\", { names = [\"a\", \"b\"] })", "A;B;", ""},
		{"template without its value", "templatefile(\"motd.tpl\", {})", "", "motd.tpl"},
		{"template with no map", "templatefile(\"motd.tpl\", \"a\")", "", "are a map"},
		{"template of a number", "templatefile(\"number.tpl\", { n = 3 })", "3", ""},
		{"template in a template", "templatefile(\"nested.tpl\", {})", "", "templatefile"},
		{"sets", "join(\",\", toset([\"b\", \"a\", \"b\"]))", "a,b", ""},
		{"maps", "join(\",\", keys(merge({ b = 1 }, { a = 2 })))", "a,b", ""},
		{"part of a text", "tostring(strcontains(\"abc\", \"bc\"))", "true", ""},
		{"for", "join(\",\", [for name in [\"a\", \"b\"] : upper(name)])", "A,B", ""},
		{"base64", "base64encode(\"a\\n\")", "YQo=", ""},
		{"length of an object", "tostring(length({ a = 1, b = \"x\" }))", "2", ""},
		{"length of a list", "tostring(length([1, 2, 3]))", "3", ""},
		{"length of a number", "tostring(length(1))", "", "must be a list, a map or a tuple"},
		{"regex", "regex(\"[a-z]+\", \"12ab\")", "ab", ""},
		{"can", "tostring(can(regex(\"^[a-z]+$\", \"12ab\")))", "false", ""},
		{"all true", "tostring(alltrue([for n in [1, 2] : n < 3]))", "true", ""},
		{"not all true", "tostring(alltrue([true, false]))", "false", ""},
		{"all of nothing", "tostring(alltrue([]))", "true", ""},
		{"floor", "tostring(floor(4.9))", "4", ""},
		{"floor below zero", "tostring(floor(-1.5))", "-2", ""},
		{"floor of a text", "floor(\"a\")", "", "a number is required"},
		{"min", "tostring(min(12, \"3\", 54))", "3", ""},
		{"min of a list", "tostring(min([12, -3.5]...))", "-3.5", ""},
		{"min of nothing", "min()", "", "at least one number"},
		{"min of null", "min(1, null)", "", "must not be null"},
		{"max", "tostring(max(12, \"54\", 3))", "54", ""},
		{"max of a list", "tostring(max([12, -3.5]...))", "12", ""},
		{"max of nothing", "max()", "", "at least one number"},
		{"max of a text", "max(1, \"a\")", "", "a number is required"},
		{"sum", "tostring(sum([10, \"13\", 4.5]))", "27.5", ""},
		{"sum of a set", "tostring(sum(toset([1, 2, 2])))", "3", ""},
		{"sum of nothing", "sum([])", "", "the list is empty"},
		{"sum of texts", "sum([\"1\", \"a\"])", "", "must be a list of numbers"},
		{"sum of null", "sum([1, null])", "", "must be a list of numbers"},
		{"sum of a map", "sum({ a = 1 })", "", "must be a list of numbers"},
		{"sum of a number", "sum(1)", "", "must be a list of numbers"},
		{"numbers in a template", "templatefile(\"numbers.tpl\", { n = [1, 2.5] })", "1 2.5 2 3.5", ""},
		{"unknown", "nope()", "", "no function named"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := errors.Join(os.WriteFile(filepath.Join(dir, "motd"), []byte("hello"), 0o600),
				os.WriteFile(filepath.Join(dir, "motd.tpl"), []byte("%{ for name in names }${upper(name)};%{ endfor }"), 0o600),
				os.WriteFile(filepath.Join(dir, "number.tpl"), []byte("${n}"), 0o600),
				os.WriteFile(filepath.Join(dir, "numbers.tpl"), []byte(`${min(n...)} ${max(n...)} ${floor(max(n...))} ${sum(n)}`), 0o600),
				os.WriteFile(filepath.Join(dir, "nested.tpl"), []byte("${templatefile(\"motd\", {})}"), 0o600),
				os.WriteFile(filepath.Join(dir, "binary"), []byte{0xff}, 0o600),
				os.WriteFile(filepath.Join(dir, "main.hcl"), []byte("locals { x = "+tt.expr+" }\n"), 0o600)); err != nil {
				t.Fatal(err)
			}
			config, diags := Load(dir, nil, nil)
			if tt.wantError != "" {
				wantError(t, diags, tt.wantError, 1)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if got := config.Locals["x"].Value.AsString(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFunctionsOfHiddenValues calls the functions with values that are
// sensitive, not known yet, or both.
func TestFunctionsOfHiddenValues(t *testing.T) {
	const variables = `
variable "secret" {
  default   = "hunter2"
  sensitive = true
}
variable "pin" {
  default   = 1234
  sensitive = true
}
variable "later" { type = string }
variable "later_number" { type = number }
variable "later_list" { type = list(string) }
variable "later_any" {}
variable "later_secret" {
  type      = string
  sensitive = true
}
variable "later_pin" {
  type      = number
  sensitive = true
}
variable "later_secrets" {
  type      = list(string)
  sensitive = true
}
variable "later_pins" {
  type      = list(number)
  sensitive = true
}
variable "later_secret_any" { sensitive = true }
`
	tests := []struct {
		expr string
		// want is the value without its marks.
		want      cty.Value
		sensitive bool
	}{
		{"floor(var.pin)", cty.NumberIntVal(1234), true},
		{"floor(var.later_number)", cty.UnknownVal(cty.Number).RefineNotNull(), false},
		{"floor(var.later_pin)", cty.UnknownVal(cty.Number).RefineNotNull(), true},

		{"min(var.pin, 5000)", cty.NumberIntVal(1234), true},
		{"min(var.pin, 1)", cty.NumberIntVal(1), true},
		{"min(var.later_number, 1)", cty.UnknownVal(cty.Number).RefineNotNull(), false},
		{"min(var.later_pin, 1)", cty.UnknownVal(cty.Number).RefineNotNull(), true},
		{"min(var.later_number, var.pin)", cty.UnknownVal(cty.Number).RefineNotNull(), true},

		{"max(var.pin, 1)", cty.NumberIntVal(1234), true},
		{"max(var.pin, 5000)", cty.NumberIntVal(5000), true},
		{"max(var.later_number, 1)", cty.UnknownVal(cty.Number).RefineNotNull(), false},
		{"max(var.later_pin, 1)", cty.UnknownVal(cty.Number).RefineNotNull(), true},
		{"max(var.later_number, var.pin)", cty.UnknownVal(cty.Number).RefineNotNull(), true},

		{"sum([var.pin, 1])", cty.NumberIntVal(1235), true},
		{"sum([1, var.later_number])", cty.UnknownVal(cty.Number).RefineNotNull(), false},
		{"sum([1, var.later_pin])", cty.UnknownVal(cty.Number).RefineNotNull(), true},
		{"sum(var.later_pins)", cty.UnknownVal(cty.Number).RefineNotNull(), true},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			config, diags := load(t, map[string]string{"main.hcl": variables + "locals { x = " + tt.expr + " }\noutput \"x\" { value = local.x }\n"})
			value := config.Locals["x"].Value
			if got, _ := value.UnmarkDeep(); !got.RawEquals(tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
			if IsSensitive(value) != tt.sensitive {
				t.Errorf("got sensitive = %v, want %v", !tt.sensitive, tt.sensitive)
			}
			if tt.sensitive {
				wantError(t, diags, "uses a sensitive value", 0)
			} else if diags.HasErrors() {
				t.Error(diags)
			}
		})
	}
}

func TestFunctionErrorsHideSensitiveValues(t *testing.T) {
	for _, expr := range []string{
		"floor(var.secret)", "min(var.secret, 1)", "max(var.secret, 1)", "sum([var.secret])", "sum(var.secret)",
	} {
		_, diags := load(t, map[string]string{"main.hcl": "variable \"secret\" {\n  default = \"hunter2\"\n  sensitive = true\n}\nlocals { x = " + expr + " }\n"})
		if !diags.HasErrors() || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("%s: got %v, want an error without the value", expr, diags)
		}
	}
}
