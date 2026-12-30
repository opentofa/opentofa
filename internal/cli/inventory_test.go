// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// A saved plan asks the data sources again: it does nothing without their answer, or with
// another one that changes what is to be done.
func TestSavedPlanWithoutTheInventory(t *testing.T) {
	objects, files := t.TempDir(), t.TempDir()
	dir := configure(t, fmt.Sprintf(`providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = %q }
data "test_thing" "fleet" { name = "fleet" }
host "m" {
  for_each   = toset([data.test_thing.fleet.id])
  connection = "local"
}
resource "file" "motd" {
  for_each = host.m
  host     = host.m[each.key]
  path     = "%s/${each.key}"
  content  = "hello\n"
}
`, objects, files))
	providertest.Link(t, dir)
	inventory := providertest.Path(objects, "fleet")
	answer := func(id string) {
		overwrite(t, inventory, `{"name":"fleet","size":1,"id":"`+id+`","secret":"hidden of it","rule":[]}`)
	}
	answer("web1")
	saved := filepath.Join(t.TempDir(), "web.plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", saved)

	if err := os.Remove(inventory); err != nil {
		t.Fatal(err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", saved)
	wantContains(t, stderr, "No object has this name.")
	answer("web2")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", saved)
	wantContains(t, stderr, `file.motd["web1"]: create, and now no change`)
	if entries, err := os.ReadDir(files); err != nil || len(entries) > 0 {
		t.Errorf("got %v and %v, want nothing done", entries, err)
	}
	answer("web1")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", saved)
	if _, err := os.Stat(filepath.Join(files, "web1")); err != nil {
		t.Error(err)
	}
}
