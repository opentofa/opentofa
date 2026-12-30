// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
)

// readBackend writes a file in a directory and reads where its state is.
func readBackend(t *testing.T, text string) (*Backend, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	place, _, diags := ReadBackend(dir)
	if diags.HasErrors() {
		return place.Backend, diags
	}
	return place.Backend, nil
}

func TestReadBackend(t *testing.T) {
	const required = "bucket = \"states\"\n  path = \"web/prod\"\n  region = \"eu-west-3\"\n"
	tests := []struct {
		name, text string
		want       *Backend
	}{
		{"none", "locals {\n  a = var.undeclared\n}\n", nil},
		{"aws", "state \"s3\" {\n  " + required + "}\n", &Backend{Bucket: "states", Path: "web/prod", Region: "eu-west-3"}},
		{"endpoint", "variable \"a\" {}\nstate \"s3\" {\n  " + required + "  endpoint = \"https://s3.example.org/\"\n}\n",
			&Backend{Bucket: "states", Path: "web/prod", Region: "eu-west-3", Endpoint: "https://s3.example.org"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readBackend(t, tt.text)
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	if got, _, diags := ReadBackend(t.TempDir()); got != (StatePlace{}) || diags.HasErrors() {
		t.Errorf("got %v and %v, want the default without a configuration", got, diags)
	}
}

func TestReadBackendErrors(t *testing.T) {
	block := func(bucket, path, region, endpoint string) string {
		return fmt.Sprintf("state \"s3\" {\n  bucket = %s\n  path = %s\n  region = %s\n  endpoint = %s\n}\n", bucket, path, region, endpoint)
	}
	const bucket, path, region, endpoint = `"states"`, `"web"`, `"r"`, `"https://a"`
	tests := []struct {
		name, text, want string
		line             int
	}{
		{"syntax", "state {", "", 0},
		{"kind", "state \"consul\" {}\n", `The kinds are "s3"`, 1},
		{"missing", "state \"s3\" {\n  bucket = \"states\"\n  path = \"web\"\n}\n", `"region" is required`, 1},
		{"secret", "state \"s3\" {\n  bucket = \"states\"\n  path = \"web\"\n  region = \"r\"\n  secret_key = \"a\"\n}\n", `named "secret_key" is not expected`, 5},
		{"twice", block(bucket, path, region, endpoint) + block(bucket, path, region, endpoint), "already declared", 7},
		{"variable", block("var.bucket", path, region, endpoint), "Variables not allowed", 2},
		{"bucket", block(`"No"`, path, region, endpoint), "name of a bucket", 2},
		{"empty path", block(bucket, `""`, region, endpoint), "The path starts", 3},
		{"path above", block(bucket, `"../web"`, region, endpoint), "The path starts", 3},
		{"path with a slash", block(bucket, `"web/"`, region, endpoint), "The path starts", 3},
		{"region", block(bucket, path, `null`, endpoint), "region is needed", 4},
		{"no url", block(bucket, path, region, `"s3.example.org"`), "URL of the server", 5},
		{"credentials", block(bucket, path, region, `"https://a:b@c"`), "URL of the server", 5},
		{"in clear", block(bucket, path, region, `"http://s3.example.org"`), "starts with https://", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, diags := ReadBackend(dir)
			if tt.line == 0 {
				if !diags.HasErrors() {
					t.Error("got no error")
				}
				return
			}
			wantError(t, diags, tt.want, tt.line)
		})
	}
	for _, local := range []string{"http://127.0.0.1:3900", "http://localhost:9000", "http://[::1]:9000"} {
		if _, err := readBackend(t, block(bucket, path, region, `"`+local+`"`)); err != nil {
			t.Errorf("%s: got %v, want no error", local, err)
		}
	}
}

func TestReadBackendShowsNoSecret(t *testing.T) {
	dir := t.TempDir()
	text := "variable \"a\" {\n  sensitive = true\n  default = \"hunter2\" oops\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, files, diags := ReadBackend(dir)
	var shown strings.Builder
	if err := hcl.NewDiagnosticTextWriter(&shown, files, 80, false).WriteDiagnostics(diags); err != nil {
		t.Fatal(err)
	}
	if !diags.HasErrors() || strings.Contains(shown.String(), "hunter2") {
		t.Errorf("got %q, want an error without the value", shown.String())
	}
}

func TestStateBlock(t *testing.T) {
	const block = "state \"s3\" {\n  bucket = \"states\"\n  path = \"web\"\n  region = \"r\"\n}\n"
	if _, diags := load(t, map[string]string{"main.hcl": block}); diags.HasErrors() {
		t.Error(diags)
	}
	_, diags := load(t, map[string]string{"a.hcl": block, "b.hcl": block})
	wantError(t, diags, "already declared", 1)
	_, diags = load(t, map[string]string{"main.hcl": "state \"consul\" {}\n"})
	wantError(t, diags, "The kinds are", 1)

	dir := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "web"), 0o700),
		os.WriteFile(filepath.Join(dir, "web", "main.hcl"), []byte("\n"+block), 0o600),
		os.WriteFile(filepath.Join(dir, "main.hcl"), []byte("module \"web\" { source = \"./web\" }\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	_, diags = Load(dir, nil, nil)
	wantError(t, diags, "State in a module", 2)
}

func TestEncrypted(t *testing.T) {
	const bucket = "  bucket = \"states\"\n  path = \"web\"\n  region = \"r\"\n"
	tests := []struct {
		name, text string
		clear      bool
		// want is the error, at a line.
		want string
		line int
	}{
		{"local", "state \"local\" {\n  encrypted = false\n}\n", true, "", 0},
		{"local by default", "state \"local\" {}\n", false, "", 0},
		{"local encrypted", "state \"local\" {\n  encrypted = true\n}\n", false, "", 0},
		{"bucket", "state \"s3\" {\n" + bucket + "  encrypted = false\n}\n", true, "", 0},
		{"bucket by default", "state \"s3\" {\n" + bucket + "}\n", false, "", 0},
		{"variable", "variable \"a\" { default = false }\nstate \"local\" {\n  encrypted = var.a\n}\n", false, "Variables not allowed", 3},
		{"text", "state \"local\" {\n  encrypted = \"false\"\n}\n", false, "This is true, the default, or false", 2},
		{"null", "state \"s3\" {\n  encrypted = null\n" + bucket + "}\n", false, "This is true, the default, or false", 2},
		{"unknown", "state \"local\" {\n  path = \"a\"\n}\n", false, `named "path" is not expected`, 2},
		{"twice", "state \"local\" {}\nstate \"s3\" {\n" + bucket + "}\n", false, "already declared", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			got, _, diags := ReadBackend(dir)
			_, all := Load(dir, nil, nil)
			if tt.want != "" {
				wantError(t, diags, tt.want, tt.line)
				wantError(t, all, tt.want, tt.line)
				return
			}
			if diags.HasErrors() || all.HasErrors() {
				t.Fatal(diags, all)
			}
			if got.Clear != tt.clear || !got.Declared {
				t.Errorf("got %+v, want it in clear: %v", got, tt.clear)
			}
		})
	}
}
