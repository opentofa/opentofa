// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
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
