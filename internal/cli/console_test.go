// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConsole(t *testing.T) {
	dir, files := several(t, "")
	state := filepath.Join(dir, ".tofa", "state.age")
	before, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := run(t, ExitOK, "1 + 1\n\n[\n  test_thing.a.id,\n]\nfile.many[\"a\"].path\nvar.password\n[file.secret]\nupper(\"last\")", "-chdir="+dir, "console")
	wantContains(t, stdout, "2\n[\"id of a\"]\n\""+files+"/a\"\n(sensitive value)\n")
	wantContains(t, stdout, "\"LAST\"\n")
	wantNo(t, stdout+stderr, "hunter2")
	if stderr != "" {
		t.Errorf("got %q, want nothing without a terminal", stderr)
	}
	if after, err := os.ReadFile(state); err != nil || string(after) != string(before) {
		t.Errorf("got %v, want the state as it was", err)
	}

	stdout, stderr = run(t, ExitError, "file.none\n1\n", "-chdir="+dir, "console")
	wantContains(t, stderr, "file.none is not declared")
	if stdout != "" {
		t.Errorf("got %q, want nothing after a mistake", stdout)
	}
	stdout, _ = run(t, ExitOK, "exit\n1\n", "-chdir="+dir, "console")
	if stdout != "" {
		t.Errorf("got %q, want nothing after exit", stdout)
	}

	// Nothing was applied yet.
	fresh := configure(t, severalText(t.TempDir())+"variable \"unset\" { type = string }\noutput \"unset\" { value = var.unset }\n")
	if err := os.Symlink(filepath.Join(dir, "terraform-provider-test"), filepath.Join(fresh, "terraform-provider-test")); err != nil {
		t.Fatal(err)
	}
	stdout, stderr = run(t, ExitOK, "test_thing.a.id\nvar.unset\n", "-chdir="+fresh, "console")
	wantContains(t, stdout, "(known after apply)\n(known after apply)\n")
	wantContains(t, stderr, "var.unset has no value: give one with -var")
	stdout, _ = run(t, ExitOK, "var.unset\n", "-chdir="+fresh, "console", "-var", "unset=here")
	wantContains(t, stdout, "\"here\"\n")
}

func TestConsoleOfAUnit(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	stack := filepath.Join(parent, "prod")
	run(t, ExitOK, "", "-chdir="+stack, "apply", "-auto-approve")
	_, stderr := run(t, ExitError, "1\n", "-chdir="+stack, "console")
	wantContains(t, stderr, "-unit")
	stdout, _ := run(t, ExitOK, "var.name\nvar.text\n", "-chdir="+stack, "console", "-unit", "web")
	if stdout != "\"web\"\n(sensitive value)\n" {
		t.Errorf("got %q", stdout)
	}
}
