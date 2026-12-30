// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state/statetest"
)

// environments writes two stacks that share the configurations of their units.
// Each one writes in its own directory.
func environments(t *testing.T, state func(name string) string) (parent, files string) {
	t.Helper()
	parent, files = t.TempDir(), t.TempDir()
	unit := `host "me" { connection = "local" }
variable "dir" { type = string }
variable "text" {
  type      = string
  sensitive = true
}
variable "name" { type = string }
resource "file" "a" {
  host    = host.me
  path    = "${var.dir}/${var.name}"
  content = var.text
}
output "path" { value = file.a.path }
output "text" {
  value     = "${var.text}!"
  sensitive = true
}
`
	texts := map[string]string{"units/file/main.hcl": unit}
	for _, name := range []string{"prod", "staging"} {
		texts[name+"/stack.hcl"] = state(name) + fmt.Sprintf(`locals { dir = "%s/%s" }
unit "network" {
  source = "../units/file"
  inputs = { dir = local.dir, name = "network", text = "%s" }
}
unit "web" {
  source = "../units/file"
  inputs = { dir = local.dir, name = "web", text = "after ${unit.network.path} ${unit.network.text}" }
}
`, files, name, name)
		if err := os.Mkdir(filepath.Join(files, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range texts {
		if err := os.MkdirAll(filepath.Join(parent, filepath.Dir(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		overwrite(t, filepath.Join(parent, name), text)
	}
	return parent, files
}

func TestStack(t *testing.T) {
	server := statetest.New(t)
	tests := []struct {
		name  string
		state func(string) string
	}{
		{"local", func(string) string { return "" }},
		{"bucket", func(name string) string { return strings.Replace(stateBlock(server), "\"web\"", "\""+name+"\"", 1) }},
		{"in clear", func(string) string { return inClear }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parent, files := environments(t, tt.state)
			prod, staging := filepath.Join(parent, "prod"), filepath.Join(parent, "staging")
			stdout, _ := run(t, ExitOK, "", "validate", prod)
			wantContains(t, stdout, "== unit.web\nThe configuration is valid.")
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan")
			wantContains(t, stdout, "== unit.web\nNot planned: it needs unit.network, not applied yet.")

			// The answers come together.
			stdout, _ = run(t, ExitOK, "yes\nyes\n", "-chdir="+prod, "apply")
			if strings.Index(stdout, "== unit.network") > strings.Index(stdout, "== unit.web") || strings.Contains(stdout, "prod!") {
				t.Errorf("got the wrong order, or a secret, in:\n%s", stdout)
			}
			wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")
			run(t, ExitOK, "", "-chdir="+staging, "apply", "-auto-approve")
			wantText(t, files+"/staging/web", "after "+files+"/staging/network staging!")
			for _, dir := range []string{prod, staging} {
				stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
				if strings.Count(stdout, "No changes") != 2 {
					t.Errorf("got changes in:\n%s", stdout)
				}
			}
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "output")
			wantContains(t, stdout, "== unit.network\npath = \""+files+"/prod/network\"")
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "output", "-unit", "web", "-raw", "path")
			wantContains(t, stdout, files+"/prod/web")
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "show", "-json", "-unit", "web")
			wantContains(t, stdout, "\"file.a\"")

			// The plan of a unit goes in a file too.
			overwrite(t, files+"/prod/web", "drift")
			planFile := filepath.Join(t.TempDir(), "plan")
			run(t, ExitOK, "", "-chdir="+prod, "plan", "-unit", "web", "-out", planFile)
			// A plan in clear is the one of the working directory.
			t.Chdir(prod)
			run(t, ExitOK, "", "apply", planFile)
			wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")

			// The other environment stays as it is.
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve")
			if strings.Index(stdout, "== unit.web") > strings.Index(stdout, "== unit.network") {
				t.Errorf("got the wrong order in:\n%s", stdout)
			}
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve")
			if strings.Count(stdout, "Nothing to remove.") != 2 {
				t.Errorf("got:\n%s", stdout)
			}
			if left, err := os.ReadDir(files + "/prod"); err != nil || len(left) > 0 {
				t.Errorf("got %v and %v, want no file", left, err)
			}
			wantText(t, files+"/staging/network", "staging")
		})
	}
}

func TestStackStopsAtAFailure(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	if err := os.Remove(files + "/prod"); err != nil {
		t.Fatal(err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+prod, "apply", "-auto-approve")
	wantContains(t, stderr, "stopped at unit.network")
	wantContains(t, stderr, "Not done: unit.web.")
	if err := os.Mkdir(files+"/prod", 0o700); err != nil {
		t.Fatal(err)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+prod, "apply", "-auto-approve", "-unit", "web")
	wantContains(t, stderr, "it needs unit.network, not applied yet")
	_, stderr = run(t, ExitError, "yes\nno\n", "-chdir="+prod, "apply")
	wantContains(t, stderr, "stopped at unit.web")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve", "-unit", "web")
	wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")
}

func TestPlanOfAStackWithChanges(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	overwrite(t, files+"/prod/network", "drift")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan")
	wantContains(t, stdout, "Planned with the outputs of the last apply of unit.network, which has changes to make.")

	// A unit that is no longer declared is not forgotten.
	text, err := os.ReadFile(prod + "/stack.hcl")
	if err != nil {
		t.Fatal(err)
	}
	overwrite(t, prod+"/stack.hcl", string(text[:strings.Index(string(text), "unit \"web\"")]))
	_, stderr := run(t, ExitOK, "", "-chdir="+prod, "plan")
	wantContains(t, stderr, "unit.web is no longer declared and still manages 1 resources")
}

func TestStackShowsWhereAValueIsGiven(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	text := "unit \"a\" {\n  source = \"../units/file\"\n  inputs = { other = 1 }\n}\n"
	overwrite(t, parent+"/prod/stack.hcl", text)
	_, stderr := run(t, ExitError, "", "validate", parent+"/prod")
	wantContains(t, stderr, "3:   inputs = { other = 1 }")
	wantContains(t, stderr, "var.other, which is not declared")
}

func TestStackOptions(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	for _, command := range [][]string{{"show", "-json"}, {"output", "-json"}, {"push"}, {"force-unlock", "-force", "ID"}, {"state", "rm", "file.a"}, {"import", "file.a", "x"}, {"run", "action.command.x"}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + prod}, command...)...)
		wantContains(t, stderr, "is a stack: name one of its units with -unit: network, web")
	}
	_, stderr := run(t, ExitError, "", "-chdir="+prod, "plan", "-unit", "other")
	wantContains(t, stderr, "has no unit \"other\"")
	_, stderr = run(t, ExitError, "", "-chdir="+filepath.Join(parent, "units", "file"), "plan", "-unit", "web")
	wantContains(t, stderr, "is not a stack")
	_, stderr = run(t, ExitError, "", "-chdir="+prod, "plan", "-var", "a=b")
	wantContains(t, stderr, "takes neither -var")
	run(t, ExitError, "", "validate", "-unit", "web", prod)
	run(t, ExitError, "", "-chdir="+prod, "test", "-unit", "web")
	run(t, ExitError, "", "-chdir="+prod, "docs", "-unit", "web")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "init")
	wantContains(t, stdout, "Same configuration as a former unit.")
}

func TestPlanOfTheRemovalOfAStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan", "-destroy")
	if strings.Count(stdout, "Nothing to remove.") != 2 {
		t.Errorf("got:\n%s", stdout)
	}
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan", "-destroy")
	if strings.Count(stdout, "Plan: 1 to delete.") != 2 || strings.Index(stdout, "== unit.web") > strings.Index(stdout, "== unit.network") || strings.Contains(stdout, "Planned with") {
		t.Errorf("got:\n%s", stdout)
	}
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-destroy", "-unit", "web", "-out", planFile)
	run(t, ExitOK, "", "-chdir="+prod, "apply", planFile)
	wantAbsent(t, files+"/prod/web")
	wantText(t, files+"/prod/network", "prod")
}
