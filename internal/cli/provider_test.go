// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func TestObjectOfAProvider(t *testing.T) {
	dir := configure(t, `providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "`+t.TempDir()+`" }
resource "test_thing" "a" { name = "a" }
output "id" { value = test_thing.a.id }
`)
	providertest.Link(t, dir)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "test_thing.a: create\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, `id = "id of a"`)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
	wantContains(t, stdout, `"id": "id of a"`)
	wantContains(t, stdout, `"secret": "sensitive"`)
	if strings.Contains(stdout, "secret of a") || strings.Contains(stdout, "private") {
		t.Errorf("got a secret in:\n%s", stdout)
	}

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "test_thing.a")
	wantContains(t, stdout, "test_thing.a: forgotten")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "1 to create")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "test_thing.a: delete done")
}
