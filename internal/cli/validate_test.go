// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// TestMain keeps the tests away from the key of the user, and from its logs.
func TestMain(m *testing.M) {
	providertest.Serve()
	transporttest.Serve()
	for _, one := range os.Environ() {
		if name, _, _ := strings.Cut(one, "="); strings.HasPrefix(name, "TOFA_LOG") || name == "TF_LOG" {
			_ = os.Unsetenv(name)
		}
	}
	dir, err := os.MkdirTemp("", "tofa-cli-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt")); err != nil {
		panic(err)
	}
	if err := os.Setenv("TOFA_CREDENTIALS_FILE", filepath.Join(dir, "credentials.json")); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// configure writes a configuration in a directory and returns its path.
func configure(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidate(t *testing.T) {
	valid := configure(t, `host "web1" { address = "10.0.0.11" }`)
	invalid := configure(t, "\nlocals {\n  a = local.b\n}\n")
	unknownType := configure(t, "host \"me\" { connection = \"local\" }\nresource \"fil\" \"a\" { host = host.me }\n")
	variable := configure(t, "variable \"address\" {}\n")
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"valid", []string{"validate", valid}, ExitOK, "The configuration is valid.\n", ""},
		{"invalid", []string{"validate", invalid}, ExitError, "", "main.hcl line 3"},
		{"unknown type", []string{"validate", unknownType}, ExitError, "", `no resource type "fil"`},
		{"variable", []string{"validate", "-var", "address=a=b", variable}, ExitOK, "The configuration is valid.\n", ""},
		{"undeclared variable", []string{"validate", "-var", "host=a", variable}, ExitError, "", "var.host, which is not declared"},
		{"variable without value", []string{"validate", "-var", "address", variable}, ExitUsage, "", "NAME=VALUE"},
		{"no configuration", []string{"validate", t.TempDir()}, ExitError, "", "No configuration file"},
		{"help", []string{"validate", "-help"}, ExitOK, helpOf("validate"), ""},
		{"unknown option", []string{"validate", "-unknown"}, ExitUsage, "", "-unknown"},
		{"two directories", []string{"validate", "a", "b"}, ExitUsage, "", `unexpected argument "b"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runFrom(t, tt.args, strings.NewReader(""), &stdout, &stderr); code != tt.code {
				t.Errorf("exit code: got %d, want %d", code, tt.code)
			}
			if stdout.String() != tt.stdout {
				t.Errorf("stdout: got %q, want %q", stdout.String(), tt.stdout)
			}
			if tt.stderr == "" && stderr.Len() > 0 {
				t.Errorf("stderr: got %q, want nothing", stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr: got %q, want %q in it", stderr.String(), tt.stderr)
			}
		})
	}
}

func TestValidateCurrentDirectory(t *testing.T) {
	t.Chdir(configure(t, `host "web1" { address = "10.0.0.11" }`))
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"validate"}, strings.NewReader(""), &stdout, &stderr); code != ExitOK {
		t.Errorf("exit code: got %d, want %d: %s", code, ExitOK, stderr.String())
	}
}

func TestValidateAsJSON(t *testing.T) {
	type found struct {
		Valid       bool
		Errors      int `json:"error_count"`
		Warnings    int `json:"warning_count"`
		Diagnostics []diagnostic
	}
	valid := configure(t, `host "web1" { address = "10.0.0.11" }`)
	stdout, stderr := run(t, ExitOK, "", "validate", "-json", valid)
	if got := decoded[found](t, stdout); !got.Valid || got.Errors != 0 || got.Diagnostics == nil || len(got.Diagnostics) != 0 || stderr != "" {
		t.Errorf("got %+v and %q", got, stderr)
	}

	invalid := configure(t, "locals {\n  a = local.b\n  c = var.d\n}\n")
	stdout, stderr = run(t, ExitError, "", "validate", "-json", invalid)
	got := decoded[found](t, stdout)
	if got.Valid || got.Errors != 2 || len(got.Diagnostics) != 2 || stderr != "" {
		t.Fatalf("got %+v and %q, want two errors", got, stderr)
	}
	for i, one := range got.Diagnostics {
		if one.Severity != "error" || one.Summary == "" || one.Detail == "" || one.Range == nil || one.Range.Start.Line != i+2 || one.Range.Filename != filepath.Join(invalid, "main.hcl") {
			t.Errorf("got %+v, want an error at the line %d", one, i+2)
		}
	}

	for _, dir := range []string{t.TempDir(), filepath.Join(valid, "missing")} {
		stdout, _ = run(t, ExitError, "", "validate", "-json", dir)
		if got := decoded[found](t, stdout); got.Valid || got.Errors != 1 {
			t.Errorf("%s: got %+v, want one error", dir, got)
		}
	}
}

func TestValidateAStackAsJSON(t *testing.T) {
	dir := configure(t, "unit \"a\" { source = \"./a\" }\nunit \"b\" { source = \"./b\" }\n")
	for name, text := range map[string]string{"a": "output \"x\" { value = 1 }\n", "b": "locals { x = local.y }\n"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		rewrite(t, filepath.Join(dir, name), text)
	}
	stdout, _ := run(t, ExitError, "", "validate", "-json", dir)
	got := decoded[struct{ Diagnostics []diagnostic }](t, stdout)
	if len(got.Diagnostics) != 1 || got.Diagnostics[0].Unit != "b" {
		t.Errorf("got %+v, want the unit of the error", got.Diagnostics)
	}
}
