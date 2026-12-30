// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/state/statetest"
)

// inWorkspaces is a configuration that manages one file for each environment.
func inWorkspaces(files string) string {
	return fmt.Sprintf(`variable "env" { default = "none" }
host "me" { connection = "local" }
resource "file" "env" {
  host    = host.me
  path    = "%s/${var.env}"
  content = "x"
}
output "env" { value = var.env }
`, files)
}

func wantFile(t *testing.T, path string, want bool) {
	t.Helper()
	if _, err := os.Stat(path); (err == nil) != want {
		t.Errorf("%s: got %v, want it there: %t", path, err, want)
	}
}

func TestWorkspacesOfAState(t *testing.T) {
	server := statetest.New(t)
	for name, backend := range map[string]string{"here": "", "bucket": stateBlock(server)} {
		t.Run(name, func(t *testing.T) {
			files := t.TempDir()
			dir := configure(t, backend+inWorkspaces(files))
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "workspace", "show")
			if stdout != "default\n" {
				t.Errorf("got %q", stdout)
			}
			_, stderr := run(t, ExitOK, "", "-chdir="+dir, "workspace", "new", "eu")
			wantContains(t, stderr, "two workspaces must not manage the same thing")
			stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "plan", "-var", "env=eu", "-out", filepath.Join(files, "saved"))
			wantContains(t, stdout, "Plan: 1 to create.")
			wantContains(t, stderr, "Workspace: eu.")

			// The plan is the one of its workspace, whatever is selected since.
			run(t, ExitOK, "", "-chdir="+dir, "workspace", "select", "default")
			run(t, ExitOK, "", "-chdir="+dir, "apply", filepath.Join(files, "saved"))
			wantFile(t, filepath.Join(files, "eu"), true)
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "output", "-raw", "env")
			wantContains(t, stdout, "none")
			t.Setenv("TOFA_WORKSPACE", "eu")
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "output", "-raw", "env")
			wantContains(t, stdout, "eu")
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "workspace", "list")
			if stdout != "  default\n* eu\n" {
				t.Errorf("got %q", stdout)
			}
			t.Setenv("TOFA_WORKSPACE", "ue")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan")
			wantContains(t, stderr, "there is no workspace ue")
			t.Setenv("TOFA_WORKSPACE", "../eu")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan")
			wantContains(t, stderr, "is not the name of a workspace")
			t.Setenv("TOFA_WORKSPACE", "")

			_, stderr = run(t, ExitError, "", "-chdir="+dir, "workspace", "new", "eu")
			wantContains(t, stderr, "already exists")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "workspace", "delete", "eu")
			wantContains(t, stderr, "still manages 1 resources")
			_, stderr = run(t, ExitOK, "", "-chdir="+dir, "workspace", "delete", "-force", "eu")
			copies, err := filepath.Glob(filepath.Join(dir, ".tofa", "deleted", "eu-*.age"))
			if err != nil || len(copies) != 1 {
				t.Fatalf("got %v and %v, want a copy of the state", copies, err)
			}
			wantContains(t, stderr, copies[0])
			wantFile(t, filepath.Join(files, "eu"), true)
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "workspace", "list")
			if stdout != "* default\n" {
				t.Errorf("got %q", stdout)
			}

			// The copy gives the workspace back.
			run(t, ExitOK, "", "-chdir="+dir, "workspace", "new", "eu")
			run(t, ExitOK, "", "-chdir="+dir, "state", "push", copies[0])
			run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-var", "env=eu")
			wantFile(t, filepath.Join(files, "eu"), false)
			wantFile(t, filepath.Join(files, "none"), true)
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "workspace", "delete", "eu")
			wantContains(t, stderr, "select another one first")
			run(t, ExitOK, "", "-chdir="+dir, "workspace", "select", "default")
			run(t, ExitOK, "", "-chdir="+dir, "workspace", "delete", "eu")
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
			wantContains(t, stdout, "No changes")
		})
	}
}

// TestWorkspaceOfAnotherComputer finds the workspaces of a bucket.
func TestWorkspaceOfAnotherComputer(t *testing.T) {
	text := stateBlock(statetest.New(t)) + inWorkspaces(t.TempDir())
	first, second := configure(t, text), configure(t, text)
	run(t, ExitOK, "", "-chdir="+first, "workspace", "new", "eu")
	run(t, ExitOK, "", "-chdir="+first, "apply", "-auto-approve", "-var", "env=eu")
	stdout, _ := run(t, ExitOK, "", "-chdir="+second, "workspace", "list")
	if stdout != "* default\n  eu\n" {
		t.Errorf("got %q", stdout)
	}
	run(t, ExitOK, "", "-chdir="+second, "workspace", "select", "eu")
	stdout, _ = run(t, ExitOK, "", "-chdir="+second, "plan", "-var", "env=eu")
	wantContains(t, stdout, "No changes")
	_, stderr := run(t, ExitError, "", "-chdir="+second, "workspace", "select", "us")
	wantContains(t, stderr, "there is no workspace us")
}

// TestRemoteStateOfTheDefaultWorkspace checks that the workspace of a configuration is
// not looked for in another one.
func TestRemoteStateOfTheDefaultWorkspace(t *testing.T) {
	other := configure(t, inWorkspaces(t.TempDir()))
	run(t, ExitOK, "", "-chdir="+other, "apply", "-auto-approve")
	dir := configure(t, fmt.Sprintf("remote_state \"other\" { source = %q }\noutput \"env\" { value = remote_state.other.env }\n", "../"+filepath.Base(other)))
	run(t, ExitOK, "", "-chdir="+dir, "workspace", "new", "eu")
	t.Setenv("TOFA_WORKSPACE", "eu")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "output", "-raw", "env")
	wantContains(t, stdout, "none")
}

func TestStackHasNoWorkspace(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	stack := filepath.Join(parent, "prod")
	_, stderr := run(t, ExitError, "", "-chdir="+stack, "workspace", "new", "eu")
	wantContains(t, stderr, "a stack has no workspaces")
	t.Setenv("TOFA_WORKSPACE", "eu")
	_, stderr = run(t, ExitError, "", "-chdir="+stack, "apply", "-auto-approve")
	wantContains(t, stderr, "a stack has no workspaces")
}

func TestWorkspaceNeedsAName(t *testing.T) {
	dir := configure(t, "")
	for _, args := range [][]string{{"new"}, {"new", "../eu", dir}, {"select"}, {"delete"}, {"new", "eu", dir, "more"}, {"show", dir, "more"}} {
		run(t, ExitError, "", append([]string{"workspace"}, args...)...)
	}
}

func TestSelectOrCreate(t *testing.T) {
	server := statetest.New(t)
	text := stateBlock(server) + inWorkspaces(t.TempDir())
	first, second := configure(t, text), configure(t, text)
	_, stderr := run(t, ExitError, "", "-chdir="+first, "workspace", "select", "eu")
	wantContains(t, stderr, "there is no workspace eu")
	stdout, stderr := run(t, ExitOK, "", "-chdir="+first, "workspace", "select", "-or-create", "eu")
	wantContains(t, stdout, "The workspace eu is created and selected.")
	wantContains(t, stderr, "two workspaces must not manage the same thing")
	run(t, ExitOK, "", "-chdir="+first, "apply", "-auto-approve", "-var", "env=eu")
	// The one that exists is taken with its state, here and on another computer.
	for _, dir := range []string{first, second} {
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "workspace", "select", "-or-create", "eu")
		if stdout != "The workspace eu is selected.\n" {
			t.Errorf("got %q", stdout)
		}
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-var", "env=eu")
		wantContains(t, stdout, "No changes")
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+second, "workspace", "select", "-or-create", "default")
	wantContains(t, stdout, "The workspace default is selected.")
	run(t, ExitError, "", "-chdir="+second, "workspace", "select", "-or-create", "../eu")

	// Without an answer of the bucket, it may exist.
	server.Always(statetest.Denied)
	_, stderr = run(t, ExitError, "", "-chdir="+second, "workspace", "select", "-or-create", "us")
	if stdout, _ = run(t, ExitOK, "", "-chdir="+second, "workspace", "show"); stdout != "default\n" {
		t.Errorf("got the workspace %q after %q", stdout, stderr)
	}
}
