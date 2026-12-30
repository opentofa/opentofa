// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// several returns a configuration, once applied, that manages two instances of a file,
// one with a secret and an object of a provider.
func several(t *testing.T, before string) (dir, files string) {
	t.Helper()
	files = t.TempDir()
	dir = configure(t, before+severalText(files))
	providertest.Link(t, dir)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	return dir, files
}

func severalText(files string) string {
	return fmt.Sprintf(`variable "password" {
  default   = "hunter2"
  sensitive = true
}
host "me" { connection = "local" }
providers { test = { source = "./terraform-provider-test" } }
provider "test" { dir = %[1]q }
resource "test_thing" "a" { name = "a" }
resource "file" "many" {
  for_each = toset(["a", "b"])
  host     = host.me
  path     = "%[1]s/${each.key}"
  content  = "hello\n"
}
resource "file" "secret" {
  host       = host.me
  path       = "%[1]s/secret"
  content    = var.password
  depends_on = [file.many]
}
`, files)
}

func TestStateList(t *testing.T) {
	for name, before := range map[string]string{"encrypted": "", "in clear": "state \"local\" {\n  encrypted = false\n}\n"} {
		t.Run(name, func(t *testing.T) {
			dir, _ := several(t, before)
			t.Chdir(dir)
			stdout, _ := run(t, ExitOK, "", "state", "list")
			if want := "file.many[\"a\"]\nfile.many[\"b\"]\nfile.secret\ntest_thing.a\n"; stdout != want {
				t.Errorf("got %q, want %q", stdout, want)
			}
			stdout, _ = run(t, ExitOK, "", "state", "list", "file.many", `file.many["b"]`, "test_thing.a")
			if want := "file.many[\"a\"]\nfile.many[\"b\"]\ntest_thing.a\n"; stdout != want {
				t.Errorf("got %q, want %q", stdout, want)
			}
			stdout, _ = run(t, ExitOK, "", "state", "list", "host.me")
			if strings.Contains(stdout, "test_thing") || !strings.Contains(stdout, "file.secret") {
				t.Errorf("got %q, want what is on the host", stdout)
			}
			_, stderr := run(t, ExitError, "", "state", "list", "file.none")
			wantContains(t, stderr, "nothing in the state is file.none")
		})
	}
}

func TestStateShow(t *testing.T) {
	dir, files := several(t, "")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "show", "file.secret")
	wantContains(t, words(stdout), "# file.secret on me")
	wantContains(t, words(stdout), `path = "`+files+`/secret"`)
	wantContains(t, words(stdout), "content = (sensitive value)")
	wantContains(t, words(stdout), `depends_on = [ file.many["a"], file.many["b"], ]`)
	object, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "show", "test_thing.a")
	wantContains(t, words(object), `# test_thing.a of the provider test`)
	wantContains(t, words(object), `name = "a"`)
	asJSON, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "show", "-json", "file.secret")
	wantContains(t, asJSON, `"sha256": "sensitive"`)
	wantNo(t, stdout+object+asJSON, "hunter2")

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "state", "show", "file.many")
	wantContains(t, stderr, `choose one: file.many["a"], file.many["b"]`)
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "state", "show", "file.none")
	wantContains(t, stderr, "nothing in the state is file.none")
	run(t, ExitError, "", "state", "show")
}

func TestStateMove(t *testing.T) {
	dir, files := several(t, "")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)

	stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "state", "mv", "-dry-run", "test_thing.a", "test_thing.b")
	wantContains(t, stdout, "test_thing.a -> test_thing.b: would be moved")
	if stderr != "" {
		t.Errorf("got %q, want nothing", stderr)
	}
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)

	stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "state", "mv", "test_thing.a", "test_thing.b")
	wantContains(t, stdout, "test_thing.a -> test_thing.b: moved")
	run(t, ExitOK, "", "-chdir="+dir, "state", "mv", "file.many", "file.lots")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
	wantContains(t, words(stdout), `"depends_on": [ "file.lots[\"a\"]", "file.lots[\"b\"]" ]`)
	_, refused := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, refused, "the state changed since the plan was made")

	// The object stays the same with its new address.
	rewrite(t, dir, strings.ReplaceAll(strings.Replace(severalText(files), `"test_thing" "a"`, `"test_thing" "b"`, 1), "file.many", "file.lots"))
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, strings.Replace(string(text), `"file" "many"`, `"file" "lots"`, 1))
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")

	// The copy is the former state.
	backup := regexp.MustCompile(`-force (\S+)`).FindStringSubmatch(stderr)
	if backup == nil {
		t.Fatalf("got %q, want where the former state is", stderr)
	}
	run(t, ExitOK, "", "-chdir="+dir, "state", "push", "-force", backup[1])
	stdout, _ = run(t, ExitOK, "", "-chdir", dir, "state", "list")
	wantContains(t, stdout, "file.many[\"a\"]\nfile.many[\"b\"]\nfile.secret\ntest_thing.a\n")

	_, stderr = run(t, ExitError, "", "-chdir="+dir, "state", "mv", "file.many", "file.secret")
	wantContains(t, stderr, "file.secret is already in the state")
	run(t, ExitError, "", "state", "mv", "file.many")
	run(t, ExitError, "", "state", "mv", "a", "b", "c", "d")
}

func TestStateRemove(t *testing.T) {
	dir, files := several(t, "")
	t.Chdir(dir)
	stdout, _ := run(t, ExitOK, "", "state", "rm", "-dry-run", "file.many")
	wantContains(t, stdout, `file.many["a"]: would be forgotten`)
	stdout, _ = run(t, ExitOK, "", "state", "list")
	wantContains(t, stdout, "file.many")
	// Nothing is done when one of the names has no meaning.
	run(t, ExitError, "", "state", "rm", "file.many", "file.none")
	stdout, _ = run(t, ExitOK, "", "state", "rm", "file.many", "test_thing.a")
	wantContains(t, stdout, "file.many[\"a\"]: forgotten, nothing else was changed\nfile.many[\"b\"]: forgotten")
	stdout, _ = run(t, ExitOK, "", "state", "list")
	if stdout != "file.secret\n" {
		t.Errorf("got %q, want the rest", stdout)
	}
	wantText(t, files+"/a", "hello\n")
	run(t, ExitError, "", "state", "rm")
}

func TestStatePullAndPush(t *testing.T) {
	dir, _ := several(t, "")
	pulled, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "pull")
	if !strings.HasPrefix(pulled, "age-encryption.org/") {
		t.Errorf("got %.40q, want what is encrypted", pulled)
	}
	path := filepath.Join(t.TempDir(), "state")
	overwrite(t, path, pulled)
	run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "file.secret")

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "state", "push", path)
	wantContains(t, stderr, "the state that is there is newer. Nothing was changed")
	run(t, ExitOK, pulled, "-chdir="+dir, "state", "push", "-force", "-")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")

	other, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+other, "apply", "-auto-approve")
	_, stderr = run(t, ExitError, pulled, "-chdir="+other, "state", "push", "-")
	wantContains(t, stderr, "the one of something else")

	// A state in clear is the word of its user.
	stdout, _ = run(t, ExitOK, `{"format": 1, "serial": 99, "resources": {}}`, "-chdir="+other, "state", "push", "-")
	wantContains(t, stdout, "it now manages 0 resources")
	for _, text := range []string{"", "nothing", `{"format": 1, "resources": {"file.a": null}}`} {
		run(t, ExitError, text, "-chdir="+other, "state", "push", "-force", "-")
	}

	empty := configure(t, "locals {}\n")
	_, stderr = run(t, ExitError, "", "-chdir="+empty, "state", "pull")
	wantContains(t, stderr, "there is no state yet")
	run(t, ExitOK, pulled, "-chdir="+empty, "state", "push", "-")
	run(t, ExitError, "", "state", "push")
	run(t, ExitError, "", "-chdir="+dir, "state", "pull", "-var", "a=b")
}

func TestStateReplaceProvider(t *testing.T) {
	dir, files := several(t, "")
	stdout, _ := run(t, ExitError, "no\n", "-chdir="+dir, "state", "replace-provider", "test", "other")
	wantContains(t, stdout, "manage these objects of test:\ntest_thing.a\n")
	wantContains(t, stdout, "Nothing was changed.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "replace-provider", "-auto-approve", "test", "other")
	wantContains(t, stdout, "The provider other now manages the objects of test: 1.")

	// What is no longer declared is deleted by the provider that has the new name.
	rewrite(t, dir, fmt.Sprintf("providers { other = { source = \"./terraform-provider-test\" } }\nprovider \"other\" { dir = %q }\n", files))
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "test_thing.a: delete")

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "state", "replace-provider", "test", "other")
	wantContains(t, stderr, "no object of the provider test")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "state", "replace-provider", "hashicorp/random", "org/random")
	wantContains(t, stderr, "change it in the providers block")
	run(t, ExitError, "", "state", "replace-provider", "test")
}

// TestStateSubcommandsElsewhere uses a state in a bucket, one in clear and the one of a
// unit.
func TestStateSubcommandsElsewhere(t *testing.T) {
	server := statetest.New(t)
	for name, before := range map[string]string{"bucket": stateBlock(server), "clear": "state \"local\" {\n  encrypted = false\n}\n"} {
		t.Run(name, func(t *testing.T) {
			dir, _ := several(t, before)
			_, stderr := run(t, ExitOK, "", "-chdir="+dir, "state", "mv", "file.secret", "file.other")
			wantContains(t, stderr, filepath.Join(dir, ".tofa", "backups"))
			run(t, ExitOK, "", "-chdir", dir, "state", "rm", "file.other")
			pulled, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "pull")
			if inClear := strings.HasPrefix(pulled, "{"); inClear != (name == "clear") {
				t.Errorf("got %.40q", pulled)
			}
			run(t, ExitOK, pulled, "-chdir="+dir, "state", "push", "-")
		})
	}

	parent, _ := environments(t, func(string) string { return "" })
	stack := filepath.Join(parent, "prod")
	run(t, ExitOK, "", "-chdir="+stack, "apply", "-auto-approve")
	_, stderr := run(t, ExitError, "", "-chdir", stack, "state", "list")
	wantContains(t, stderr, "-unit")
	run(t, ExitOK, "", "-chdir", stack, "state", "rm", "-unit", "web", "file.a")
	stdout, _ := run(t, ExitOK, "", "-chdir", stack, "state", "list", "-unit", "network")
	if stdout != "file.a\n" {
		t.Errorf("got %q, want the other unit as it was", stdout)
	}
}

func TestShowOfTheState(t *testing.T) {
	dir, _ := several(t, "output \"secret\" {\n  value     = var.password\n  sensitive = true\n}\noutput \"name\" { value = test_thing.a.name }\n")
	text, _ := run(t, ExitOK, "", "-chdir="+dir, "show")
	for _, want := range []string{`# file.many["a"] on me`, "# file.secret on me", "content = (sensitive value)", "# test_thing.a of the provider test", `Outputs: name = "a"`} {
		wantContains(t, words(text), want)
	}
	asJSON, _ := run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
	if want, _ := run(t, ExitOK, "", "-chdir="+dir, "show", "-json"); asJSON != want {
		t.Errorf("got %s, want what tofa state writes", asJSON)
	}
	t.Chdir(dir)
	if here, _ := run(t, ExitOK, "", "show"); here != text {
		t.Errorf("got %s, want the state of the current directory", here)
	}
	wantNo(t, text+asJSON, "hunter2")

	stdout, _ := run(t, ExitOK, "", "-chdir="+configure(t, "locals {}\n"), "show")
	wantContains(t, stdout, "There is no state yet")
	run(t, ExitOK, "", "plan", "-out", "a.plan")
	run(t, ExitError, "", "show", "-unit", "web", "a.plan")
}

func TestStateRemoveOfAHost(t *testing.T) {
	for _, name := range []string{"file.motd", "host.me"} {
		t.Run(name, func(t *testing.T) {
			dir, path := managed(t)
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "rm", name)
			wantContains(t, stdout, "file.motd: forgotten")
			if _, err := os.Stat(path); err != nil {
				t.Errorf("got %v, want the file to stay", err)
			}
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
			wantContains(t, stdout, "Plan: 1 to adopt.")
			_, stderr := run(t, ExitError, "", "-chdir="+dir, "state", "rm", name)
			wantContains(t, stderr, "nothing in the state is "+name)
		})
	}
}
