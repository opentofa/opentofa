// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
)

// load writes files, given by name, in a directory and loads it.
func load(t *testing.T, files map[string]string) (*Config, hcl.Diagnostics) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir, nil, nil)
}

// wantError checks that the only diagnostic holds the text and, unless line
// is 0, that it points to that line.
func wantError(t *testing.T, diags hcl.Diagnostics, text string, line int) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("got %d diagnostics, want 1: %v", len(diags), diags)
	}
	if got := diags[0].Summary + "; " + diags[0].Detail; !strings.Contains(got, text) {
		t.Errorf("got %q, want %q in it", got, text)
	}
	if line == 0 {
		return
	}
	if diags[0].Subject == nil {
		t.Fatalf("the diagnostic has no position: %v", diags[0])
	}
	if got := diags[0].Subject.Start.Line; got != line {
		t.Errorf("line: got %d, want %d", got, line)
	}
}

func TestLoadSelectsFiles(t *testing.T) {
	config, diags := load(t, map[string]string{
		"a.hcl":               "",
		"b.hcl":               "",
		".terraform.lock.hcl": "not { valid",
		"notes.txt":           "not { valid",
	})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	if len(config.Files) != 2 {
		t.Errorf("got %d files, want 2", len(config.Files))
	}
}

func TestLoadReportsSyntaxError(t *testing.T) {
	config, diags := load(t, map[string]string{"main.hcl": "\nlocals {\n  a = \n}\n"})
	wantError(t, diags, "Invalid expression", 3)
	if len(config.Files) != 1 {
		t.Errorf("got %d files, want the source of the error", len(config.Files))
	}
}

func TestLoadWithoutFile(t *testing.T) {
	_, diags := load(t, nil)
	wantError(t, diags, "No configuration file", 0)
}

func TestLoadMissingDirectory(t *testing.T) {
	_, diags := Load(filepath.Join(t.TempDir(), "missing"), nil, nil)
	wantError(t, diags, "Cannot read the configuration directory", 0)
}
