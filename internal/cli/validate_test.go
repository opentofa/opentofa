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
		{"help", []string{"validate", "-help"}, ExitOK, usage, ""},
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
