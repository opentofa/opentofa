// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// detailed runs plan -detailed-exitcode.
func detailed(t *testing.T, code int, dir string, args ...string) (stdout, stderr string) {
	t.Helper()
	return run(t, code, "", append([]string{"-chdir=" + dir, "plan", "-detailed-exitcode"}, args...)...)
}

func TestDetailedExitCode(t *testing.T) {
	ownKey(t)
	dir, path := managed(t)
	detailed(t, ExitChanges, dir)
	run(t, ExitOK, "", "-chdir="+dir, "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-detailed-exitcode=false")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	detailed(t, ExitOK, dir)
	detailed(t, ExitOK, dir, "-refresh-only")
	stdout, _ := detailed(t, ExitOK, dir, "-json")
	if !json.Valid([]byte(stdout)) {
		t.Errorf("got %s, want JSON", stdout)
	}

	overwrite(t, path, "found\n")
	detailed(t, ExitChanges, dir, "-refresh-only")
	stdout, _ = detailed(t, ExitChanges, dir, "-json")
	if !json.Valid([]byte(stdout)) {
		t.Errorf("got %s, want JSON", stdout)
	}
	planFile := filepath.Join(t.TempDir(), "plan")
	detailed(t, ExitChanges, dir, "-out", planFile)
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	detailed(t, ExitOK, dir, "-out", planFile)

	// Only the outputs change, then only the form of the state.
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	with := string(text) + "output \"a\" { value = \"b\" }\n"
	rewrite(t, dir, with)
	stdout, _ = detailed(t, ExitChanges, dir)
	wantContains(t, stdout, "only the outputs change")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	detailed(t, ExitOK, dir)
	rewrite(t, dir, inClear+with)
	stdout, _ = detailed(t, ExitChanges, dir)
	wantContains(t, stdout, "will be written in clear")
}

// TestDetailedExitCodeOfAMistake checks that 2 never stands for one.
func TestDetailedExitCodeOfAMistake(t *testing.T) {
	dir, _ := managed(t)
	for _, args := range [][]string{
		{"-chdir=" + dir, "plan", "-detailed-exitcode", "-unknown"},
		{"-chdir=" + dir, "plan", "-unknown", "-detailed-exitcode"},
		{"plan", "-detailed-exitcode", dir, "other"},
		{"-unknown", "plan", "-detailed-exitcode"},
		{"plna", "-detailed-exitcode"},
		{"-chdir=" + configure(t, "a = 1\n"), "plan", "-detailed-exitcode"},
	} {
		run(t, ExitError, "", args...)
	}
	run(t, ExitUsage, "", "-chdir="+dir, "plan", "-unknown")
	t.Setenv("TOFA_LOG", "unknown")
	detailed(t, ExitError, dir)
	run(t, ExitUsage, "", "-chdir="+dir, "plan")
}

func TestDetailedExitCodeOfAStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	stdout, _ := detailed(t, ExitChanges, prod)
	wantContains(t, stdout, "Not planned:")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	detailed(t, ExitOK, prod)

	// The first unit changes, and not the last one.
	overwrite(t, files+"/prod/network", "drift")
	detailed(t, ExitChanges, prod)
	detailed(t, ExitChanges, prod, "-refresh-only")
	detailed(t, ExitChanges, prod, "-unit", "network")
	detailed(t, ExitOK, prod, "-unit", "web")

	// A failure goes before the changes of another unit.
	if err := os.Remove(files + "/prod/web"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(files+"/prod/web", 0o700); err != nil {
		t.Fatal(err)
	}
	_, stderr := detailed(t, ExitError, prod)
	wantContains(t, stderr, "stopped at unit.web")
}

func TestDetailedExitCodeOfARemoval(t *testing.T) {
	dir, _ := managed(t)
	detailed(t, ExitOK, dir, "-destroy")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	detailed(t, ExitChanges, dir, "-destroy")
	detailed(t, ExitChanges, dir, "-destroy", "-json")
	detailed(t, ExitError, dir, "-destroy", "-refresh-only")

	parent, _ := environments(t, func(string) string { return "" })
	prod, planFile := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	forms := [][]string{{}, {"-json"}, {"-out", planFile}}
	for _, form := range forms {
		detailed(t, ExitOK, prod, append([]string{"-destroy"}, form...)...)
	}
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve", "-unit", "web")
	for _, form := range forms {
		detailed(t, ExitChanges, prod, append([]string{"-destroy"}, form...)...)
	}
	run(t, ExitOK, "", "-chdir="+prod, "apply", planFile)
	detailed(t, ExitOK, prod, "-destroy")
}

func TestDetailedExitCodeOfAWholeStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod, planFile := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	forms := [][]string{{"-json"}, {"-out", planFile}, {"-json", "-out", planFile}}
	// Nothing is there to record, but a unit is left out.
	stdout, _ := detailed(t, ExitChanges, prod, "-refresh-only", "-json")
	wantPlanned(t, stdout, "network:; web: it needs unit.network, not applied yet")
	for _, form := range forms {
		detailed(t, ExitChanges, prod, form...)
	}
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	for _, form := range forms {
		detailed(t, ExitOK, prod, form...)
	}
	overwrite(t, files+"/prod/network", "drift")
	for _, form := range forms {
		detailed(t, ExitChanges, prod, form...)
	}
	stdout, _ = detailed(t, ExitChanges, prod, "-json")
	wantPlanned(t, stdout, "network: update; web:")

	// A unit that fails goes before the changes of the other one.
	if err := os.Remove(files + "/prod/web"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(files+"/prod/web", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, form := range forms {
		detailed(t, ExitError, prod, form...)
	}
}
