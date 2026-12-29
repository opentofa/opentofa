// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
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
		{"unknown", "nope()", "", "no function named"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := errors.Join(os.WriteFile(filepath.Join(dir, "motd"), []byte("hello"), 0o600),
				os.WriteFile(filepath.Join(dir, "motd.tpl"), []byte("%{ for name in names }${upper(name)};%{ endfor }"), 0o600),
				os.WriteFile(filepath.Join(dir, "number.tpl"), []byte("${n}"), 0o600),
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
