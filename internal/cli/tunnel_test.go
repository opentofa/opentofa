// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// tunnelled returns a configuration whose provider reaches its API through a
// machine, and a function that writes it again with another size of its object.
func tunnelled(t *testing.T, host string) (dir string, write func(size int)) {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	objects := t.TempDir()
	dir = configure(t, "")
	providertest.Link(t, dir)
	write = func(size int) {
		rewrite(t, dir, fmt.Sprintf(`providers {
  test = { source = "./terraform-provider-test" }
}
host "server" { address = %q }
tunnel "api" {
  host    = host.server
  address = %q
}
provider "test" {
  dir = %q
  api = tunnel.api.address
}
resource "test_thing" "a" {
  name = "a"
  size = %d
}
`, host, server.Listener.Addr(), objects, size))
	}
	write(1)
	return dir, write
}

func TestTunnel(t *testing.T) {
	ssh := transporttest.Install(t)
	dir, write := tunnelled(t, "web")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-ssh-config", "/lab")
	ssh.WantNothingLeft(t, 1)
	for _, arguments := range ssh.Started(t) {
		if i := slices.Index(arguments, "-F"); i < 0 || arguments[i+1] != "/lab" {
			t.Errorf("got %q, want the configuration given to ssh", arguments)
		}
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	ssh.WantNothingLeft(t, 2)

	// The tunnel has another port when the plan is made again.
	write(2)
	planFile := filepath.Join(t.TempDir(), "plan")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	wantContains(t, stdout, "1 to update")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "test_thing.a: update done")
	ssh.WantNothingLeft(t, 4)

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "test_thing.a: delete done")
	ssh.WantNothingLeft(t, 5)
}

func TestTunnelFailure(t *testing.T) {
	ssh := transporttest.Install(t)
	dir, _ := tunnelled(t, transporttest.Closed)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stderr, "Failure of tunnel.api: the SSH server of closed refuses a tunnel to ")
	ssh.WantNothingLeft(t, 1)
}

func TestImportThroughATunnel(t *testing.T) {
	ssh := transporttest.Install(t)
	dir, _ := tunnelled(t, "web")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	// The object stays, and the state forgets it.
	if err := os.RemoveAll(filepath.Join(dir, ".tofa")); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "import", "test_thing.a", "a", "-ssh-config", "/lab")
	wantContains(t, stdout, "test_thing.a: imported")
	ssh.WantNothingLeft(t, 2)
	if !slices.ContainsFunc(slices.Collect(maps.Values(ssh.Started(t))), func(arguments []string) bool { return slices.Contains(arguments, "/lab") }) {
		t.Error("the import did not give its configuration to ssh")
	}

	dir, _ = tunnelled(t, transporttest.Closed)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "import", "test_thing.a", "a")
	wantContains(t, stderr, "Failure of tunnel.api")
	wantContains(t, stderr, "the SSH server of closed refuses a tunnel to ")
	ssh.WantNothingLeft(t, 3)
}

// TestTunnelReachesNothing checks and tests a configuration whose tunnel goes
// through a machine that cannot be reached.
func TestTunnelReachesNothing(t *testing.T) {
	ssh := transporttest.Install(t)
	dir, _ := tunnelled(t, transporttest.Unreachable)
	run(t, ExitOK, "", "validate", dir)
	if err := os.Mkdir(filepath.Join(dir, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	rewrite(t, filepath.Join(dir, "tests"), "run \"name\" {\n  assert { condition = test_thing.a.name == \"a\" }\n}\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "test")
	if !strings.Contains(stdout, "1 passed") {
		t.Errorf("got %q", stdout)
	}
	ssh.WantNothingLeft(t, 0)
}
