// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func TestRefresh(t *testing.T) {
	dir, files := several(t, "")
	drift := func(text string) {
		overwrite(t, filepath.Join(files, "a"), text)
		overwrite(t, filepath.Join(files, "secret"), "letmein "+text)
	}
	drift("found\n")
	if err := os.Remove(providertest.Path(files, "a")); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-refresh-only")
	wantContains(t, stdout, `file.many["a"] on me: refresh`)
	wantContains(t, stdout, "test_thing.a: forget\n  drift: deleted outside of tofa")
	wantContains(t, stdout, "Plan: 2 to refresh, 1 to forget.")
	wantNo(t, stdout, "hunter2")
	wantNo(t, stdout, "letmein")

	stdout, _ = run(t, ExitError, "no\n", "-chdir="+dir, "apply", "-refresh-only")
	wantContains(t, stdout, "Nothing was changed.")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-refresh-only", "-out", planFile)
	asJSON, _ := run(t, ExitOK, "", "show", "-json", planFile)
	wantContains(t, asJSON, `"action":"forget"`)
	wantNo(t, asJSON, "letmein")

	stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "refresh")
	wantContains(t, stdout, "Changes applied: 3.")
	wantContains(t, stderr, "The former state is in")
	wantText(t, filepath.Join(files, "a"), "found\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "refresh")
	wantContains(t, stdout, "No changes: the state has what is there.")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "the state changed since the plan was made")

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantNo(t, stdout, "drift")
	wantContains(t, stdout, "Plan: 1 to create, 2 to update.")

	// A saved plan does the same.
	drift("again\n")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-refresh-only", "-out", planFile)
	run(t, ExitError, "", "-chdir="+dir, "apply", "-refresh-only", planFile)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "Changes applied: 2.")
	wantText(t, filepath.Join(files, "a"), "again\n")
}

func TestRefreshOfAStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	stack := filepath.Join(parent, "prod")
	run(t, ExitOK, "", "-chdir="+stack, "apply", "-auto-approve")
	overwrite(t, filepath.Join(files, "prod", "web"), "found")
	stdout, _ := run(t, ExitOK, "", "-chdir="+stack, "refresh")
	wantContains(t, stdout, "== unit.web\nfile.a on me: refresh")
	stdout, _ = run(t, ExitOK, "", "-chdir="+stack, "refresh", "-unit", "web")
	wantContains(t, stdout, "No changes")
	run(t, ExitError, "", "-chdir="+stack, "refresh", "-auto-approve")
}
