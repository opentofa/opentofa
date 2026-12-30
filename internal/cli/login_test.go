// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoginAndLogout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tofa", "credentials.json")
	t.Setenv("TOFA_CREDENTIALS_FILE", path)
	stdout, stderr := run(t, ExitOK, "hunter2\n", "login", "Registry.example.org")
	wantContains(t, stdout, "The token of registry.example.org is in "+path)
	wantNo(t, stdout+stderr, "hunter2")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantContains(t, string(text), `"token": "hunter2"`)

	stdout, _ = run(t, ExitOK, "", "logout", "registry.example.org")
	wantContains(t, stdout, "It is still valid")
	_, stderr = run(t, ExitError, "", "logout", "registry.example.org")
	wantContains(t, stderr, "there is no token for it")
	_, stderr = run(t, ExitError, "", "login", "registry.example.org")
	wantContains(t, stderr, "this is not a token")

	for _, args := range [][]string{{"login"}, {"login", "registry.example.org", "hunter2"}, {"login", "https://hunter2"}, {"logout"}} {
		_, stderr := run(t, ExitError, "", args...)
		wantNo(t, stderr, "hunter2")
	}
}

// TestInitRefusesTokensThatOthersRead checks that init does not use them.
func TestInitRefusesTokensThatOthersRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	t.Setenv("TOFA_CREDENTIALS_FILE", path)
	run(t, ExitOK, "hunter2\n", "login", "registry.example.org")
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // This is what is refused.
		t.Fatal(err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+configure(t, ""), "init")
	wantContains(t, stderr, "chmod 600")
	wantNo(t, stderr, "hunter2")
}
