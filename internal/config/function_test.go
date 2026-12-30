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
		{"cidrhost", "cidrhost(\"10.8.0.0/24\", 1)", "10.8.0.1", ""},
		{"cidrhost past a byte", "cidrhost(\"10.8.0.0/16\", 258)", "10.8.1.2", ""},
		{"cidrhost from an address of the network", "cidrhost(\"10.8.0.77/24\", 1)", "10.8.0.1", ""},
		{"cidrhost from the end", "cidrhost(\"10.8.0.0/24\", -2)", "10.8.0.254", ""},
		{"cidrhost of IPv6", "cidrhost(\"fd00:1::/64\", 256)", "fd00:1::100", ""},
		{"cidrhost of one address", "cidrhost(\"10.8.0.7/32\", 0)", "10.8.0.7", ""},
		{"cidrhost of all addresses", "cidrhost(\"0.0.0.0/0\", -1)", "255.255.255.255", ""},
		{"cidrhost out of the network", "cidrhost(\"10.8.0.0/24\", 256)", "", "only has 256 addresses"},
		{"cidrhost before the network", "cidrhost(\"10.8.0.0/24\", -257)", "", "only has 256 addresses"},
		{"cidrhost with a fraction", "cidrhost(\"10.8.0.0/24\", 1.5)", "", "whole number"},
		{"cidrhost without a network", "cidrhost(\"10.8.0.0\", 1)", "", "must be a network"},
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
		{"jsondecode", "jsondecode(\"{\\\"a\\\": [1, {\\\"b\\\": \\\"x\\\"}]}\").a[1].b", "x", ""},
		{"jsondecode null", "tostring(jsondecode(\"null\") == null)", "true", ""},
		{"jsondecode what is not JSON", "jsondecode(\"[1,\")", "", "EOF"},
		{"csvdecode", "jsonencode(csvdecode(\"id,name\\n1,\\\"a,b\\\"\\n2,\\n\"))", "[{\"id\":\"1\",\"name\":\"a,b\"},{\"id\":\"2\",\"name\":\"\"}]", ""},
		{"csvdecode without a line", "jsonencode(csvdecode(\"id,name\\n\"))", "[]", ""},
		{"csvdecode a short line", "csvdecode(\"id,name\\n1\\n\")", "", "wrong number of fields"},
		{"csvdecode the same name twice", "csvdecode(\"id,id\\n1,2\\n\")", "", "duplicate column name"},
		{"compact", "jsonencode(compact([\"a\", \"\", null, \"b\"]))", "[\"a\",\"b\"]", ""},
		{"compact nothing", "jsonencode(compact([\"\", null]))", "[]", ""},
		{"compact numbers", "jsonencode(compact([1, \"\"]))", "[\"1\"]", ""},
		{"compact a text", "compact(\"a\")", "", "list of string required"},
		{"distinct", "jsonencode(distinct([\"b\", \"a\", \"b\", null, null]))", "[\"b\",\"a\",null]", ""},
		{"distinct lists", "jsonencode(distinct([[\"a\"], [\"a\"], [\"b\"]]))", "[[\"a\"],[\"b\"]]", ""},
		{"distinct nothing", "jsonencode(distinct([]))", "[]", ""},
		{"element", "element([\"a\", \"b\", \"c\"], 1)", "b", ""},
		{"element past the end", "element([\"a\", \"b\", \"c\"], 4)", "b", ""},
		{"element from the end", "element([\"a\", \"b\", \"c\"], -1)", "c", ""},
		{"element far before the start", "element(tolist([\"a\", \"b\", \"c\"]), -4)", "c", ""},
		{"element of nothing", "element([], 0)", "", "an empty list"},
		{"element of a set", "element(toset([\"a\"]), 0)", "", "cannot read elements from set"},
		{"element with a fraction", "element([\"a\"], 0.5)", "", "invalid index"},
		{"flatten", "jsonencode(flatten([[\"a\", [\"b\", []]], [], toset([\"c\"]), \"d\"]))", "[\"a\",\"b\",\"c\",\"d\"]", ""},
		{"flatten null and a map", "jsonencode(flatten([null, [null], { a = [1] }]))", "[null,null,{\"a\":[1]}]", ""},
		{"flatten an empty list", "jsonencode(flatten([]))", "[]", ""},
		{"flatten a text", "flatten(\"a\")", "", "can only flatten lists"},
		{"flatten null", "flatten(null)", "", "must not be null"},
		{"one", "one([\"a\"])", "a", ""},
		{"one of a set", "one(toset([\"a\"]))", "a", ""},
		{"one of nothing", "tostring(one([]) == null)", "true", ""},
		{"one of an empty list", "tostring(one(tolist([])) == null)", "true", ""},
		{"one of null", "tostring(one([null]) == null)", "true", ""},
		{"one of two", "one([\"a\", \"b\"])", "", "zero or one element"},
		{"one of a list of two", "one(tolist([\"a\", \"b\"]))", "", "zero or one element"},
		{"one of a text", "one(\"a\")", "", "zero or one element"},
		{"slice", "jsonencode(slice([\"a\", \"b\", \"c\", \"d\"], 1, 3))", "[\"b\",\"c\"]", ""},
		{"slice of a list", "jsonencode(slice(tolist([\"a\", \"b\"]), 1, 2))", "[\"b\"]", ""},
		{"empty slice", "jsonencode(slice([\"a\"], 1, 1))", "[]", ""},
		{"slice past the end", "slice([\"a\"], 0, 2)", "", "greater than the length"},
		{"slice before the start", "slice([\"a\"], -1, 1)", "", "less than zero"},
		{"slice backwards", "slice([\"a\", \"b\"], 1, 0)", "", "greater than end index"},
		{"slice of a set", "slice(toset([\"a\"]), 0, 1)", "", "cannot slice a set"},
		{"lists in a template", "templatefile(\"lists.tpl\", { l = [\"a\", \"b\"] })", "ab a b", ""},
		{"starts with", "tostring(startswith(\"hello world\", \"hello\"))", "true", ""},
		{"does not start with", "tostring(startswith(\"hello world\", \"world\"))", "false", ""},
		{"starts with nothing", "tostring(startswith(\"\", \"\"))", "true", ""},
		{"starts with a longer text", "tostring(startswith(\"a\", \"ab\"))", "false", ""},
		{"null starts with", "startswith(null, \"a\")", "", "must not be null"},
		{"start in a template", "templatefile(\"start.tpl\", { t = \"abc\" })", "true", ""},
		{"try", "try({ a = \"x\" }.a, \"none\")", "x", ""},
		{"try a missing attribute", "try({ a = \"x\" }.b, \"none\")", "none", ""},
		{"try with no success", "try({ a = \"x\" }.b, tonumber(\"y\"))", "", "no expression succeeded"},
		{"try nothing", "try()", "", "at least one argument"},
		{"try an undeclared local", "try(local.none, \"a\")", "", "local.none is not declared"},
		{"coalesce", "coalesce(null, \"\", \"a\", \"b\")", "a", ""},
		{"coalesce nulls at the end", "coalesce(\"a\", null, tonumber(null))", "a", ""},
		{"coalesce nulls in the middle", "coalesce(\"\", null, \"\", null, \"b\")", "b", ""},
		{"coalesce a null of another type", "coalesce(tolist(null), \"a\")", "a", ""},
		{"coalesce a null number", "coalesce(tonumber(null), \"a\")", "a", ""},
		{"coalesce a null text and a list", "jsonencode(coalesce(tostring(null), [\"a\"], null))", "[\"a\"]", ""},
		{"coalesce nulls of several types", "coalesce(null, tolist(null), tonumber(null))", "", "every argument is null or an empty text"},
		{"coalesce a list", "coalesce([\"\", \"b\"]...)", "b", ""},
		{"coalesce a number and a text", "coalesce(1, \"a\")", "1", ""},
		{"coalesce false", "tostring(coalesce(null, false, true))", "false", ""},
		{"coalesce empty lists", "jsonencode(coalesce(null, [], [\"a\"]))", "[]", ""},
		{"coalesce empty texts", "coalesce(null, \"\")", "", "every argument is null or an empty text"},
		{"coalesce nothing", "coalesce()", "", "at least one argument"},
		{"coalesce several types", "coalesce({}, \"a\")", "", "do not have the same type"},
		{"coalesce lists", "jsonencode(coalescelist([], [\"a\"], [\"b\"]))", "[\"a\"]", ""},
		{"coalesce a null list", "jsonencode(coalescelist(tolist(null), tolist([\"a\"])))", "[\"a\"]", ""},
		{"coalesce only empty lists", "coalescelist([], [])", "", "no non-null arguments"},
		{"coalesce no list", "coalescelist()", "", "at least one argument"},
		{"coalesce a set", "coalescelist(toset([\"a\"]))", "", "must be lists or tuples"},
		{"first in a template", "templatefile(\"first.tpl\", { v = {} })", "none a b", ""},
		{"nonsensitive", "nonsensitive(\"a\")", "a", ""},
		{"nonsensitive null", "tostring(nonsensitive(null) == null)", "true", ""},
		{"shown in a template", "templatefile(\"shown.tpl\", { t = \"a\" })", "a", ""},
		{"md5", "md5(\"hello world\")", "5eb63bbbe01eeed093cb22bb8f5acdc3", ""},
		{"md5 of an accent", "md5(\"é\")", "66ddcd97cfdeabb2f6fb8a999b4bc76f", ""},
		{"md5 of nothing", "md5(\"\")", "d41d8cd98f00b204e9800998ecf8427e", ""},
		{"md5 of null", "md5(null)", "", "must not be null"},
		{"md5 in a template", "templatefile(\"md5.tpl\", { t = \"hello world\" })", "5eb63bbbe01eeed093cb22bb8f5acdc3", ""},
		{"unknown", "nope()", "", "no function named"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := errors.Join(os.WriteFile(filepath.Join(dir, "motd"), []byte("hello"), 0o600),
				os.WriteFile(filepath.Join(dir, "motd.tpl"), []byte("%{ for name in names }${upper(name)};%{ endfor }"), 0o600),
				os.WriteFile(filepath.Join(dir, "number.tpl"), []byte("${n}"), 0o600),
				os.WriteFile(filepath.Join(dir, "numbers.tpl"), []byte(`${min(n...)} ${max(n...)} ${floor(max(n...))} ${sum(n)}`), 0o600),
				os.WriteFile(filepath.Join(dir, "lists.tpl"), []byte(`${join("", distinct(compact(flatten([l, l, ""]))))} ${element(l, 2)} ${one(slice(l, 1, 2))}`), 0o600),
				os.WriteFile(filepath.Join(dir, "start.tpl"), []byte(`${startswith(t, "a")}`), 0o600),
				os.WriteFile(filepath.Join(dir, "first.tpl"), []byte(`${try(v.none, "none")} ${coalesce("", "a")} ${coalescelist([], ["b"])[0]}`), 0o600),
				os.WriteFile(filepath.Join(dir, "shown.tpl"), []byte(`${nonsensitive(t)}`), 0o600),
				os.WriteFile(filepath.Join(dir, "md5.tpl"), []byte("${md5(t)}"), 0o600),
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
		{"compact([\"\", var.secret])", cty.ListVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"compact([\"a\", var.later])", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), false},
		{"compact([\"a\", var.later_secret])", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), true},
		{"compact(var.later_secrets)", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), true},

		{"distinct([var.secret, var.secret])", cty.ListVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"distinct([\"a\", var.later])", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), false},
		{"distinct([\"a\", var.later_secret])", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), true},
		{"distinct(var.later_secrets)", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), true},

		{"element([\"a\", var.secret], 1)", cty.StringVal("hunter2"), true},
		{"element([\"a\", var.secret], 0)", cty.StringVal("a"), false},
		{"element([var.later, var.secret], 0)", cty.UnknownVal(cty.String), false},
		{"element([\"a\", \"b\"], var.pin)", cty.StringVal("a"), true},
		{"element(var.later_list, 0)", cty.UnknownVal(cty.String), false},
		{"element(var.later_secrets, 0)", cty.UnknownVal(cty.String), true},
		{"element([\"a\", var.secret], var.later_number)", cty.DynamicVal, true},
		{"element([\"a\", \"b\"], var.later_pin)", cty.DynamicVal, true},

		{"flatten([[\"a\"], [var.secret]])", cty.TupleVal([]cty.Value{cty.StringVal("a"), cty.StringVal("hunter2")}), true},
		{"flatten([[\"a\"], [var.secret]])[0]", cty.StringVal("a"), false},
		{"flatten([[\"a\"], [var.later]])", cty.TupleVal([]cty.Value{cty.StringVal("a"), cty.UnknownVal(cty.String)}), false},
		{"flatten([[\"a\"], var.later_list])", cty.DynamicVal, false},
		{"flatten([[\"a\"], var.later_any])", cty.DynamicVal, false},
		{"flatten(var.later_list)", cty.DynamicVal, false},
		{"flatten(var.later_secrets)", cty.DynamicVal, true},
		{"flatten([var.secret, var.later_list])", cty.DynamicVal, true},
		{"flatten([\"a\", var.later_secret_any])", cty.DynamicVal, true},

		{"one([var.secret])", cty.StringVal("hunter2"), true},
		{"one([var.later])", cty.UnknownVal(cty.String), false},
		{"one([var.later_secret])", cty.UnknownVal(cty.String), true},
		{"one(var.later_list)", cty.UnknownVal(cty.String), false},
		{"one(var.later_secrets)", cty.UnknownVal(cty.String), true},
		{"one(toset([var.later, \"a\"]))", cty.UnknownVal(cty.String), false},

		{"slice([\"a\", var.secret], 1, 2)", cty.TupleVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"slice([\"a\", var.secret], 0, 1)", cty.TupleVal([]cty.Value{cty.StringVal("a")}), false},
		{"slice([\"a\", var.later], 1, 2)", cty.TupleVal([]cty.Value{cty.UnknownVal(cty.String)}), false},
		{"slice(var.later_list, 0, 1)", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), false},
		{"slice(var.later_secrets, 0, 1)", cty.UnknownVal(cty.List(cty.String)).RefineNotNull(), true},
		{"slice([\"a\", var.secret], 0, var.later_number)", cty.DynamicVal, true},
		{"startswith(var.secret, \"hunter\")", cty.True, true},
		{"startswith(\"a\", var.secret)", cty.False, true},
		{"startswith(var.later, \"a\")", cty.UnknownVal(cty.Bool).RefineNotNull(), false},
		{"startswith(var.later, \"\")", cty.True, false},
		{"startswith(\"abc-${var.later}\", \"abc\")", cty.True, false},
		{"startswith(\"abc-${var.later}\", \"x\")", cty.False, false},
		{"startswith(\"a\", var.later)", cty.UnknownVal(cty.Bool).RefineNotNull(), false},
		{"startswith(var.later_secret, \"a\")", cty.UnknownVal(cty.Bool).RefineNotNull(), true},
		{"try(var.secret, \"a\")", cty.StringVal("hunter2"), true},
		{"try(var.secret.none, var.secret)", cty.StringVal("hunter2"), true},
		{"try({ a = var.secret }.a, \"a\")", cty.StringVal("hunter2"), true},
		{"try(\"a\", var.secret)", cty.StringVal("a"), false},
		{"try(var.later, \"a\")", cty.DynamicVal, false},
		{"try(var.later_any.none, \"a\")", cty.DynamicVal, false},
		{"try(var.later_secret, \"a\")", cty.DynamicVal, true},
		{"try(var.later_secret_any.none, \"a\")", cty.DynamicVal, true},
		{"try({}.none, [var.later, var.secret])", cty.DynamicVal, true},

		{"coalesce(\"\", var.secret)", cty.StringVal("hunter2"), true},
		{"coalesce([\"\", var.secret]...)", cty.StringVal("hunter2"), true},
		{"coalesce(\"a\", var.secret)", cty.StringVal("a"), true},
		{"coalesce(null, tolist(null), var.secret)", cty.StringVal("hunter2"), true},
		{"coalesce(null, tolist(null), var.later)", cty.UnknownVal(cty.String).RefineNotNull(), false},
		{"coalesce(\"a\", var.later)", cty.StringVal("a"), false},
		{"coalesce(var.later, \"a\")", cty.UnknownVal(cty.String).RefineNotNull(), false},
		{"coalesce(var.later_any, true)", cty.UnknownVal(cty.Bool).RefineNotNull(), false},
		{"coalesce(var.later_secret, \"a\")", cty.UnknownVal(cty.String).RefineNotNull(), true},

		{"coalescelist([], [var.secret])", cty.TupleVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"coalescelist([\"a\"], [var.secret])", cty.TupleVal([]cty.Value{cty.StringVal("a")}), true},
		{"coalescelist([var.later], [\"a\"])", cty.TupleVal([]cty.Value{cty.UnknownVal(cty.String)}), false},
		{"coalescelist([], var.later_list)", cty.DynamicVal, false},
		{"coalescelist([], var.later_secrets)", cty.DynamicVal, true},
		{"coalescelist([\"a\"], var.later_list)", cty.TupleVal([]cty.Value{cty.StringVal("a")}), false},
		{"nonsensitive(var.secret)", cty.StringVal("hunter2"), false},
		{"nonsensitive(\"${var.secret}!\")", cty.StringVal("hunter2!"), false},
		{"nonsensitive(var.later_secret)", cty.UnknownVal(cty.String), false},
		{"nonsensitive(var.later_secret_any)", cty.DynamicVal, false},
		{"nonsensitive(var.later)", cty.UnknownVal(cty.String), false},
		{"jsondecode(\"[\\\"${var.secret}\\\"]\")", cty.TupleVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"nonsensitive([var.secret])", cty.TupleVal([]cty.Value{cty.StringVal("hunter2")}), true},
		{"nonsensitive([var.secret][0])", cty.StringVal("hunter2"), false},
		{"try(nonsensitive(var.later_secret), \"a\")", cty.DynamicVal, false},

		{"md5(var.secret)", cty.StringVal("2ab96390c7dbe3439de74d0c9b0b1767"), true},
		{"md5(var.later)", cty.UnknownVal(cty.String).RefineNotNull(), false},
		{"md5(var.later_secret)", cty.UnknownVal(cty.String).RefineNotNull(), true},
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
		"compact(var.secret)", "distinct(var.secret)", "element(var.secret, 0)", "element([\"a\"], var.secret)", "flatten(var.secret)", "one(var.secret)", "one([var.secret, var.secret])", "slice(var.secret, 0, 1)", "slice([\"a\"], 0, var.secret)",
		"startswith([var.secret], \"a\")",
		"try(var.secret.none, var.secret + 1)", "coalesce({}, var.secret)", "coalescelist(var.secret)",
		"nonsensitive(var.secret, 1)",
		"md5([var.secret])",
	} {
		_, diags := load(t, map[string]string{"main.hcl": "variable \"secret\" {\n  default = \"hunter2\"\n  sensitive = true\n}\nlocals { x = " + expr + " }\n"})
		if !diags.HasErrors() || strings.Contains(diags.Error(), "hunter2") {
			t.Errorf("%s: got %v, want an error without the value", expr, diags)
		}
	}
}

// TestMarksOfNonsensitive checks that only the mark of what is sensitive is
// removed.
func TestMarksOfNonsensitive(t *testing.T) {
	const other = mark("other")
	got, err := nonsensitive.Call([]cty.Value{cty.True.WithMarks(cty.NewValueMarks(sensitive, other))})
	if err != nil || !got.RawEquals(cty.True.Mark(other)) {
		t.Errorf("got %#v and %v, want the other mark", got, err)
	}
}
