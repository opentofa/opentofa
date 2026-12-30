// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// TestGraphReachesNothing draws a configuration whose machine cannot be reached,
// before anything is applied.
func TestGraphReachesNothing(t *testing.T) {
	ssh := transporttest.Install(t)
	dir, _ := tunnelled(t, transporttest.Unreachable)
	stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "graph")
	for _, line := range []string{`"test_thing.a" -> "provider test"`, `"provider test" -> "tunnel.api"`, `"tunnel.api" -> "host.server"`} {
		wantContains(t, stdout, line)
	}
	if again, _ := run(t, ExitOK, "", "-chdir="+dir, "graph"); again != stdout || stderr != "" {
		t.Errorf("got another drawing, or %q", stderr)
	}
	ssh.WantNothingLeft(t, 0)
	if _, err := os.Stat(filepath.Join(dir, ".tofa")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no state", err)
	}
}

func TestGraphOfARemoval(t *testing.T) {
	dir := configure(t, "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \""+t.TempDir()+"\" }\n"+
		"resource \"test_thing\" \"a\" { name = \"a\" }\nresource \"test_thing\" \"b\" { name = test_thing.a.id }\n")
	providertest.Link(t, dir)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "graph", "-type=plan-destroy")
	if strings.Contains(stdout, "test_thing") {
		t.Errorf("got %q, want nothing before the apply", stdout)
	}
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "graph")
	wantContains(t, stdout, `"test_thing.b" -> "test_thing.a"`)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "graph", "-type=plan-destroy")
	wantContains(t, stdout, `"test_thing.a" -> "test_thing.b"`)
}

func TestGraphOfAStack(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "graph")
	for _, line := range []string{
		`subgraph "cluster unit.web" {`, `"unit.web file.a" [label = "file.a"]`, `"unit.web file.a" -> "unit.web host.me"`,
		`"unit.web host.me" -> "unit.network"`, `"unit.network" -> "unit.network file.a"`,
	} {
		wantContains(t, stdout, line)
	}
	if strings.Contains(stdout, `"unit.network host.me" -> `) || strings.Contains(stdout, "prod!") {
		t.Errorf("got a unit that waits for the next one, or a secret, in:\n%s", stdout)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "graph", "-unit", "web")
	wantContains(t, stdout, `"unit.web" -> "unit.web file.a"`)
	if strings.Contains(stdout, "unit.network") {
		t.Errorf("got another unit in:\n%s", stdout)
	}

	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "graph", "-type=plan-destroy")
	wantContains(t, stdout, `"unit.network file.a" -> "unit.web"`)
	if strings.Contains(stdout, `"unit.web" -> "unit.network"`) || strings.Contains(stdout, `"unit.web file.a" -> `) {
		t.Errorf("got a unit removed after what it needs in:\n%s", stdout)
	}
}

func TestGraphErrors(t *testing.T) {
	dir := configure(t, "locals {\n  a = local.b\n  b = local.a\n}\n")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "graph")
	wantContains(t, stderr, "local.a -> local.b -> local.a")
	if stdout != "" {
		t.Errorf("got %q, want no drawing", stdout)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "graph", "-unit", "web")
	wantContains(t, stderr, "is not a stack")
	run(t, ExitError, "", "-chdir="+dir, "graph", "-unknown")
}
