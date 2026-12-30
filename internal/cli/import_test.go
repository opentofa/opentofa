// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

const testProvider = `providers {
  test = { source = "./terraform-provider-test" }
}
variable "dir" {}
provider "test" { dir = var.dir }
`

// existing puts an object in a directory, out of any state.
func existing(t *testing.T, dir, name string) {
	t.Helper()
	overwrite(t, providertest.Path(dir, name), `{"name":"`+name+`","size":1,"id":"id of it","secret":"hidden of it","rule":[]}`)
}

func wantNo(t *testing.T, got string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(got, secret) {
			t.Errorf("got %q in:\n%s", secret, got)
		}
	}
}

func TestImport(t *testing.T) {
	server := statetest.New(t)
	for name, block := range map[string]string{"local": "", "bucket": stateBlock(server)} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TOFA_KEY_FILE", filepath.Join(t.TempDir(), "key.txt"))
			objects := t.TempDir()
			given := "dir=" + objects
			dir := configure(t, block+testProvider+`variable "names" {
  default = { x = "name-of-x" }
}
variable "text" {
  default   = "name-of-y"
  sensitive = true
}
resource "test_thing" "a" {
  for_each = var.names
  name     = each.value
  size     = 1
}
resource "test_thing" "b" {
  name = var.text
  size = 2
}
`)
			providertest.Link(t, dir)
			existing(t, objects, "name-of-x")
			existing(t, objects, "name-of-y")
			stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "import", `test_thing.a["x"]`, providertest.WithRule+"name-of-x", "-var", given)
			if want := "test_thing.a[\"x\"]: imported, nothing else was changed\n  id: id of it\n" +
				"The provider also gave test_rule, not imported.\nTo see what the next apply will change, run tofa plan.\n"; stdout != want {
				t.Errorf("got %q, want %q", stdout, want)
			}
			wantContains(t, stderr, "Keep a copy of it")
			stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "import", "test_thing.b", "name-of-y", "-var", given)
			// The ID may be a secret.
			wantNo(t, stdout+stderr, "hidden of it", "name-of-y")

			_, stderr = run(t, ExitError, "", "-chdir="+dir, "import", "test_thing.b", "name-of-y", "-var", given)
			wantContains(t, stderr, "test_thing.b is already in the state")
			wantNo(t, stderr, "hidden of it", "name-of-y")

			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-var", given)
			wantContains(t, stdout, "size: 1 -> 2")
			wantContains(t, stdout, "Plan: 1 to update.")
			wantNo(t, stdout, "hidden of it", "name-of-y")
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
			wantContains(t, stdout, `"id": "id of it"`)
			wantNo(t, stdout, "hidden of it", "name-of-y", "private")

			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-var", given)
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-var", given)
			wantContains(t, stdout, "No changes")
			run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "test_thing.b")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "import", "test_thing.b", "missing-name", "-var", given)
			wantContains(t, stderr, "finds no test_thing with this ID")
			wantNo(t, stderr, "missing-name")
			run(t, ExitOK, "", "-chdir="+dir, "import", "test_thing.b", "name-of-y", "-var", given)
		})
	}
}

func TestImportInAStack(t *testing.T) {
	parent, objects := t.TempDir(), t.TempDir()
	for _, dir := range []string{"unit", "prod"} {
		if err := os.Mkdir(filepath.Join(parent, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unit, prod := filepath.Join(parent, "unit"), filepath.Join(parent, "prod")
	providertest.Link(t, unit)
	overwrite(t, filepath.Join(unit, "main.hcl"), testProvider+"variable \"name\" {}\nresource \"test_thing\" \"a\" {\n  name = var.name\n  size = 1\n}\noutput \"id\" { value = test_thing.a.id }\n")
	overwrite(t, filepath.Join(prod, "stack.hcl"), `unit "first" {
  source = "../unit"
  inputs = { dir = "`+objects+`", name = "one" }
}
unit "second" {
  source = "../unit"
  inputs = { dir = "`+objects+`", name = "after ${unit.first.id}" }
}
`)
	existing(t, objects, "after id of one")
	_, stderr := run(t, ExitError, "", "-chdir="+prod, "import", "test_thing.a", "one")
	wantContains(t, stderr, "is a stack: name one of its units with -unit: first, second")
	_, stderr = run(t, ExitError, "", "-chdir="+prod, "import", "test_thing.a", "after id of one", "-unit", "second")
	wantContains(t, stderr, "it needs unit.first, not applied yet")

	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve", "-unit", "first")
	run(t, ExitOK, "", "-chdir="+prod, "import", "test_thing.a", "after id of one", "-unit", "second")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "show", "-json", "-unit", "second")
	wantContains(t, stdout, `"name": "after id of one"`)
	stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "show", "-json", "-unit", "first")
	wantNo(t, stdout, "after id of one")
	stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan", "-unit", "second")
	wantNo(t, stdout, "test_thing.a:")
}

func TestImportNeedsTheLock(t *testing.T) {
	objects := t.TempDir()
	dir := configure(t, testProvider+"resource \"test_thing\" \"a\" { name = \"a\" }\n")
	providertest.Link(t, dir)
	existing(t, objects, "a")
	saved, _, err := store(source{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := saved.Lock()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-chdir=" + dir, "import", "test_thing.a", "a", "-var", "dir=" + objects}
	_, stderr := run(t, ExitError, "", args...)
	wantContains(t, stderr, "locked by another process")
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", args...)
}

func TestImportUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"test_thing.a"}, {"test_thing.a", ""}, {"-unit", "web", "test_thing.a"}} {
		_, stderr := run(t, ExitError, "", append([]string{"import"}, args...)...)
		wantContains(t, stderr, "import needs the address of a resource")
	}
	run(t, ExitError, "", "import", "test_thing.a", "a", "b", "c")
	for _, args := range [][]string{{"-help"}, {"test_thing.a", "-h"}} {
		stdout, _ := run(t, ExitOK, "", append([]string{"import"}, args...)...)
		wantContains(t, stdout, "Usage: tofa")
	}
}
