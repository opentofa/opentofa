// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlanFromTheState checks that -refresh=false does not see what changed outside of tofa,
// and that the apply never replaces it without a word.
func TestPlanFromTheState(t *testing.T) {
	dir, path := managed(t)
	at := "-chdir=" + dir
	run(t, ExitOK, "", at, "apply", "-auto-approve")
	if err := os.WriteFile(path, []byte("by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", at, "plan", "-refresh=false")
	wantContains(t, stdout, "No changes")
	wantContains(t, stdout, "what changed outside of tofa is not shown")
	stdout, _ = run(t, ExitOK, "", at, "plan")
	wantContains(t, stdout, "Plan: 1 to update.")

	// What was not read is not lost.
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, strings.Replace(string(text), "hello", "bye", 1))
	stdout, _ = run(t, ExitOK, "", at, "plan", "-refresh=false")
	wantContains(t, stdout, "-hello")
	wantContains(t, stdout, "+bye")
	for _, command := range []string{"apply", "destroy"} {
		_, stderr := run(t, ExitError, "", at, command, "-auto-approve", "-refresh=false")
		wantContains(t, stderr, "changed since the plan was made")
		wantText(t, path, "by hand\n")
	}
	saved := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", at, "plan", "-refresh=false", "-out="+saved)
	_, stderr := run(t, ExitError, "", at, "apply", saved)
	wantContains(t, stderr, "changed since the plan was made")

	if err := os.WriteFile(path, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // It is the mode of the resource.
		t.Fatal(err)
	}
	run(t, ExitOK, "", at, "apply", "-auto-approve", "-refresh=false")
	wantText(t, path, "bye\n")
	run(t, ExitOK, "", at, "destroy", "-auto-approve", "-refresh=false")
	wantAbsent(t, path)

	_, stderr = run(t, ExitError, "", at, "plan", "-refresh-only", "-refresh=false")
	wantContains(t, stderr, "give one of them")
}
