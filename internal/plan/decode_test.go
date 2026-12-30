// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
)

// decode decodes the resource of the given type and body.
func decodeText(t *testing.T, kind, body string) (*resource.Object, string, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	text := "variable \"unset\" {}\nhost \"me\" { connection = \"local\" }\n" +
		"resource \"" + kind + "\" \"a\" {\n  host = host.me\n" + body + "\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	configuration, diags := config.Load(dir, nil, nil)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	return decode(configuration.Resources[kind+".a"])
}

func TestDecode(t *testing.T) {
	object, key, diags := decodeText(t, "file", "path = \"/etc/motd\"\ncontent = 42\nmode = null")
	if diags.HasErrors() || key != "/etc/motd" {
		t.Fatalf("got key %q and %v", key, diags)
	}
	if want := (&resource.Object{Attributes: map[string]string{"path": "/etc/motd", "mode": "0644"}, Content: []byte("42")}); !object.Equal(want) {
		t.Errorf("got %v, want %v", object, want)
	}
}

func TestDecodeUnknownValue(t *testing.T) {
	object, key, diags := decodeText(t, "file", "path = \"/etc/motd\"\ncontent = var.unset")
	if diags.HasErrors() || key != "/etc/motd" || object != nil {
		t.Errorf("got object %v, key %q and %v", object, key, diags)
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
			_, _, diags := decodeText(t, tt.kind, tt.body)
			if len(diags) != 1 || !strings.Contains(diags[0].Detail, tt.want) || diags[0].Subject == nil {
				t.Errorf("got %v, want %q with a position", diags, tt.want)
			}
		})
	}
}
