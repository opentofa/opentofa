// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// decode decodes the resource of the given type and body.
func decode(t *testing.T, kind, body string) (*Object, bool, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	text := "variable \"unset\" {}\nhost \"me\" { connection = \"local\" }\n" +
		"resource \"" + kind + "\" \"a\" {\n  host = host.me\n" + body + "\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	configuration, diags := config.Load(dir, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	return Decode(configuration.Resources[kind+".a"])
}

func TestDecode(t *testing.T) {
	object, known, diags := decode(t, "file", "path = \"/etc/motd\"\ncontent = 42\nmode = null")
	if diags.HasErrors() || !known {
		t.Fatalf("got known %v and %v", known, diags)
	}
	if want := file("/etc/motd", "42", "0644"); !object.Equal(want) {
		t.Errorf("got %v, want %v", object, want)
	}
}

func TestDecodeUnknownValue(t *testing.T) {
	object, known, diags := decode(t, "file", "path = \"/etc/motd\"\ncontent = var.unset")
	if diags.HasErrors() || known || object != nil {
		t.Errorf("got object %v, known %v and %v", object, known, diags)
	}
}

func TestDecodeErrors(t *testing.T) {
	const content = "\ncontent = \"\""
	tests := []struct {
		name, kind, body, want string
	}{
		{"unknown type", "fil", "", "There is no resource type"},
		{"missing argument", "file", `path = "/a"`, `"content" is required`},
		{"null argument", "file", `path = null` + content, "cannot be null"},
		{"unsupported argument", "file", `path = "/a"` + content + "\ncolor = 1", `no argument "color"`},
		{"relative path", "file", `path = "a"` + content, "is absolute"},
		{"path that goes up", "file", `path = "/a/../b"` + content, "is absolute"},
		{"mode without zero", "file", `path = "/a"` + content + "\nmode = 644", "in octal"},
		{"list", "file", "path = \"/a\"\ncontent = [1]", "expected type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, diags := decode(t, tt.kind, tt.body)
			if len(diags) != 1 || !strings.Contains(diags[0].Detail, tt.want) || diags[0].Subject == nil {
				t.Errorf("got %v, want %q with a position", diags, tt.want)
			}
		})
	}
}

func TestDigest(t *testing.T) {
	const want = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got := (&Object{Content: []byte("hello")}).Digest(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
