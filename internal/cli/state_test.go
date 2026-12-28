// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	dir := configure(t, fmt.Sprintf("variable \"password\" { sensitive = true }\nhost \"me\" { connection = \"local\" }\n"+
		"resource \"file\" \"secret\" {\n  host = host.me\n  path = %q\n  content = var.password\n}\n", path))
	t.Setenv("TOFA_VAR_password", "hunter2")
	applied, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
	wantContains(t, stdout, "\"file.secret\"")
	wantContains(t, stdout, path)
	wantContains(t, stdout, "\"sha256\": \"sensitive\"")
	if strings.Contains(applied+stdout, "hunter2") || strings.Contains(stdout, "salt") {
		t.Errorf("got a secret in:\n%s%s", applied, stdout)
	}
}

func TestNewKeyIsTold(t *testing.T) {
	t.Setenv("TOFA_KEY_FILE", filepath.Join(t.TempDir(), "sub", "key.txt"))
	dir, _ := managed(t)
	_, stderr := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stderr, "Keep a copy of it")
	_, stderr = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	if stderr != "" {
		t.Errorf("got %q, want nothing", stderr)
	}
}
