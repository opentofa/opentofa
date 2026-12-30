// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

const (
	firstKey  = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	secondKey = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
)

func TestHostKey(t *testing.T) {
	texts := func(list ...string) cty.Value {
		var values []cty.Value
		for _, one := range list {
			values = append(values, cty.StringVal(one))
		}
		return cty.ListVal(values)
	}
	const problem = "is the SHA256 fingerprint of a key"
	tests := []struct {
		name, value string
		want        cty.Value
		wantError   string
	}{
		{"one", `"` + firstKey + `"`, texts(firstKey), ""},
		{"several", `["` + secondKey + `", "` + firstKey + `"]`, texts(secondKey, firstKey), ""},
		{"of a local value", "local.keys", texts(firstKey), ""},
		{"none", "null", cty.NullVal(cty.List(cty.String)), ""},
		{"not known", "var.key", cty.UnknownVal(cty.List(cty.String)), ""},
		{"empty list", "[]", cty.NilVal, "at least one fingerprint"},
		{"empty", `""`, cty.NilVal, problem},
		{"null among others", `["` + firstKey + `", null]`, cty.NilVal, problem},
		{"wrong one next to one that is not known", `[var.key, "x"]`, cty.NilVal, problem},
		{"MD5", `"MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48"`, cty.NilVal, problem},
		{"whole line", `"256 ` + firstKey + ` root@web (ED25519)"`, cty.NilVal, problem},
		{"text for ssh", `"` + firstKey + `' %h; id"`, cty.NilVal, problem},
		{"map", `{ a = "b" }`, cty.NilVal, "does not have the expected type"},
		{"sensitive", "var.secret", cty.NilVal, "cannot use a sensitive value"},
		{"sensitive in a list", "[var.secret]", cty.NilVal, "cannot use a sensitive value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config, diags := load(t, map[string]string{"main.hcl": "host \"web\" {\n  address = \"a\"\n  host_key = " + tt.value + "\n}\n" +
				"locals { keys = toset([\"" + firstKey + "\"]) }\nvariable \"key\" {}\nvariable \"secret\" {\n  default = \"" + firstKey + "\"\n  sensitive = true\n}\n"})
			if tt.wantError != "" {
				wantError(t, diags, tt.wantError, 3)
				return
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if got := config.Hosts["web"].Value.GetAttr("host_key"); !got.RawEquals(tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestHostKeyOfAnotherMachine checks that a disposable machine is not expected to have
// the key of the host whose place it takes.
func TestHostKeyOfAnotherMachine(t *testing.T) {
	tests := "host \"web\" {\n  address = \"192.0.2.10\"\n  host_key = \"" + firstKey + "\"\n}\nrun \"a\" {\n  apply = true\n  variables { host = host.web }\n}\n"
	module := strings.Replace(testedModule, "resource ", "host \"own\" {\n  address = \"192.0.2.11\"\n  host_key = \""+secondKey+"\"\n}\nresource \"file\" \"b\" {\n  host = host.own\n  path = \"/b\"\n  content = \"\"\n}\nresource ", 1)
	_, config, diags := loadTest(t, module, tests, map[string]Machine{"web": {Address: "node1"}, "own": {Address: "node2"}})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if len(config.Hosts) != 2 {
		t.Errorf("got the hosts %v", config.Hosts)
	}
	for name, host := range config.Hosts {
		if keys := host.Value.GetAttr("host_key"); !keys.IsNull() {
			t.Errorf("%s: got the key %#v for another machine", name, keys)
		}
	}
}
