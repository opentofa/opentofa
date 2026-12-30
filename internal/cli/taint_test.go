// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"path/filepath"
	"testing"
)

func TestTaint(t *testing.T) {
	dir, _ := several(t, "")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	for _, address := range []string{`file.many["a"]`, "test_thing.a"} {
		stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "taint", address)
		wantContains(t, stdout, address+": tainted, the next apply replaces it")
		wantContains(t, stderr, "The former state is in")
		_, stderr = run(t, ExitError, "", "-chdir="+dir, "taint", address)
		wantContains(t, stderr, address+" is already tainted")
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "show", "test_thing.a")
	wantContains(t, words(stdout), "tainted = true")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "Plan: 2 to replace.")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "the state changed since the plan was made")

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "untaint", "test_thing.a")
	wantContains(t, stdout, "test_thing.a: no longer tainted")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, "file.many[\"a\"]: replace done\nChanges applied: 1.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "untaint", "test_thing.a")
	wantContains(t, stderr, "test_thing.a is not tainted")
}

func TestTaintIsRefused(t *testing.T) {
	dir, _ := several(t, "resource \"directory\" \"here\" {\n  host = host.me\n  path = \""+t.TempDir()+"\"\n}\n")
	for address, want := range map[string]string{
		"file.many":           `choose one: file.many["a"], file.many["b"]`,
		"file.none":           "nothing in the state is file.none",
		"action.command.look": "tofa run action.command.look",
		"directory.here":      "directory.here: its object was there before it was managed",
	} {
		_, stderr := run(t, ExitError, "", "-chdir="+dir, "taint", address)
		wantContains(t, stderr, want)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	run(t, ExitError, "", "taint")
	run(t, ExitError, "", "untaint")
}

func TestTaintOfNothing(t *testing.T) {
	dir, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	for _, command := range []string{"taint", "untaint"} {
		run(t, ExitError, "", "-chdir="+dir, command, "file.none")
		_, stderr := run(t, ExitOK, "", "-chdir="+dir, command, "-allow-missing", "file.none")
		wantContains(t, stderr, "nothing in the state is file.none")
	}
	run(t, ExitOK, "", "-chdir="+dir, "taint", "-allow-missing", "file.motd")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "show", "file.motd")
	wantContains(t, stdout, "tainted")
}
