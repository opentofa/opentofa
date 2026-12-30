// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// tried is a module with a test that is applied, and the directory it writes in.
type tried struct {
	dir, made string
	ssh       *transporttest.SSH
}

func tryModule(t *testing.T, resources, runs string) tried {
	t.Helper()
	ssh := transporttest.Install(t)
	agents = transporttest.Agents(t)
	t.Cleanup(func() { agents = nil })
	// No key of the user is made nor used.
	t.Setenv("TOFA_KEY_FILE", filepath.Join(t.TempDir(), "key.txt"))
	made := t.TempDir()
	dir := configure(t, fmt.Sprintf("variable \"host\" { type = host }\nlocals { dir = %q }\n", made)+resources)
	tests := filepath.Join(dir, "tests")
	if err := os.Mkdir(tests, 0o700); err != nil {
		t.Fatal(err)
	}
	// Its address would be an error of ssh.
	text := "host \"web\" { address = \"" + transporttest.Unreachable + "\" }\nvariables { host = host.web }\n" + runs
	if err := os.WriteFile(filepath.Join(tests, "a.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return tried{dir: dir, made: made, ssh: ssh}
}

// wantNothingLeft checks that neither the machine nor this computer keeps anything.
func (m tried) wantNothingLeft(t *testing.T, connections int) {
	t.Helper()
	m.ssh.WantNothingLeft(t, connections)
	for _, dir := range []string{m.made, os.Getenv("TMPDIR")} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			t.Errorf("got %v (%v) in %s, want nothing left", entries, err, dir)
		}
	}
	for _, path := range []string{filepath.Join(m.dir, ".tofa"), os.Getenv("TOFA_KEY_FILE")} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: got %v, want neither a state nor a key", path, err)
		}
	}
}

const aFile = "resource \"file\" \"a\" {\n  host = var.host\n  path = \"${local.dir}/a\"\n  content = \"a\"\n}\n"

func TestTestOnAMachine(t *testing.T) {
	m := tryModule(t, aFile+"resource \"check\" \"there\" {\n  host = var.host\n  depends_on = [file.a]\n  command = \"test -f ${local.dir}/a\"\n}\n",
		"run \"applied\" {\n  apply = true\n  assert { condition = var.host.address == \"node1\" || var.host.address == \"unreachable\" }\n}\nrun \"other\" {}\n")

	stdout, _ := run(t, ExitOK, "", "-chdir="+m.dir, "test")
	if want := "a.hcl applied: pass\na.hcl other: pass\nTests: 2 passed, 0 failed.\n"; stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
	m.wantNothingLeft(t, 0)

	stdout, _ = run(t, ExitOK, "", "-chdir="+m.dir, "test", "-machine", "web=lab@node1:2222", "-ssh-config", "/lab")
	if want := "a.hcl applied: applied on node1 (host.web)\n  file.a: create done\n  check.there: create done\n  check.there: forget done\n  file.a: delete done\na.hcl applied: pass\na.hcl other: pass\nTests: 2 passed, 0 failed.\n"; stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
	for _, arguments := range m.ssh.Started(t) {
		text := strings.Join(arguments, " ")
		if !strings.Contains(text, "-F /lab -l lab -p 2222 -- node1 ") {
			t.Errorf("got the arguments %q", text)
		}
	}
	// One connection for each plan.
	m.wantNothingLeft(t, 3)
}

func TestFailuresOnAMachine(t *testing.T) {
	const applied = "run \"a\" { apply = true }\n"
	for name, tt := range map[string]struct {
		resources, runs, want string
		connections           int
	}{
		"apply": {aFile + "resource \"file\" \"b\" {\n  host = var.host\n  path = \"${local.dir}/none/b\"\n  content = file.a.path\n}\n", applied, "file.b: ", 2},
		"check": {aFile + "resource \"check\" \"no\" {\n  host = var.host\n  depends_on = [file.a]\n  command = \"false\"\n  timeout = 0\n}\n", applied, "check.no: ", 2},
		"second plan": {aFile + "resource \"command\" \"b\" {\n  host = var.host\n  depends_on = [file.a]\n  create = \"echo b >${local.dir}/a\"\n  unless = \"grep -q b ${local.dir}/a\"\n  delete = \"true\"\n}\n",
			applied, "the second plan still has changes to make", 3},
		"assertion": {aFile, "run \"a\" {\n  apply = true\n  assert { condition = var.host.address != \"node1\" }\n}\n", "Assertion failed", 3},
	} {
		t.Run(name, func(t *testing.T) {
			m := tryModule(t, tt.resources, tt.runs)
			stdout, stderr := run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
			wantContains(t, stderr, tt.want)
			wantContains(t, stdout, "  file.a: delete done\na.hcl a: fail\nTests: 0 passed, 1 failed.\n")
			m.wantNothingLeft(t, tt.connections)
		})
	}
}

func TestMachinesAreNamed(t *testing.T) {
	m := tryModule(t, aFile, "run \"a\" { apply = true }\n")
	_, stderr := run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "other=node1")
	wantContains(t, words(stderr), "-machine 'web=ADDRESS'")
	for _, arguments := range [][]string{{"-ssh-config", "/lab"}, {"-machine", "node1"}, {"-machine", "web="}, {"-machine", "web=node1", "-machine", "web=node2"}} {
		run(t, ExitUsage, "", append([]string{"-chdir=" + m.dir}, append([]string{"test"}, arguments...)...)...)
	}
	// A wrong test never reaches the machine.
	m = tryModule(t, aFile, "run \"a\" {\n  apply = true\n  assert { condition = file.a.content == \"b\" }\n}\n")
	run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
	m.wantNothingLeft(t, 0)
	m = tryModule(t, aFile, "run \"a\" {}\n")
	_, stderr = run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
	wantContains(t, stderr, "no test has apply = true")
	m.wantNothingLeft(t, 0)
}

// TestNoObjectElsewhere refuses to make what is on no machine of the test.
func TestNoObjectElsewhere(t *testing.T) {
	m := tryModule(t, "", "run \"a\" { apply = true }\n")
	rewrite(t, m.dir, fmt.Sprintf("variable \"host\" { type = host }\nproviders {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = %q }\nresource \"test_thing\" \"a\" { name = \"a\" }\n", m.made))
	providertest.Link(t, m.dir)
	run(t, ExitOK, "", "-chdir="+m.dir, "test")
	_, stderr := run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
	wantContains(t, words(stderr), `test_thing.a belongs to the provider "test", which does not run on a machine of the test`)
	m.wantNothingLeft(t, 0)
}

func TestParseMachine(t *testing.T) {
	for text, want := range map[string]config.Machine{
		"node1":             {Address: "node1"},
		"lab@10.0.0.1:2222": {Address: "10.0.0.1", User: "lab", Port: 2222},
		"a@b@node1":         {Address: "node1", User: "a@b"},
		"fd00::1":           {Address: "fd00::1"},
		"[fd00::1]":         {Address: "fd00::1"},
		"[fd00::1]:22":      {Address: "fd00::1", Port: 22},
	} {
		if got, err := parseMachine(text); err != nil || got != want {
			t.Errorf("%s: got %+v (%v), want %+v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "@node1", "lab@", "node1:", "node1:0", "node1:65536", ":22", "[fd00::1"} {
		if got, err := parseMachine(text); err == nil {
			t.Errorf("%q: got %+v, want an error", text, got)
		}
	}
}

// TestNoWorkspaceForATest checks that the workspace that is used is neither told, made
// nor changed.
func TestNoWorkspaceForATest(t *testing.T) {
	m := tryModule(t, aFile, "run \"a\" { apply = true }\n")
	t.Setenv("TOFA_WORKSPACE", "production")
	_, stderr := run(t, ExitOK, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
	if stderr != "" {
		t.Errorf("got %q, want nothing about a workspace", stderr)
	}
	m.wantNothingLeft(t, 3)
}

// TestAssertionOnWhatIsReadAfterAMachine checks a value that a provider only reads once
// the machine has what it comes after.
func TestAssertionOnWhatIsReadAfterAMachine(t *testing.T) {
	m := tryModule(t, "", "run \"a\" {\n  apply = true\n  assert { condition = data.test_thing.there.id == \"first\" }\n}\nrun \"b\" {\n  apply = true\n  assert { condition = data.test_thing.there.id == \"other\" }\n}\n")
	rewrite(t, m.dir, fmt.Sprintf(`variable "host" { type = host }
providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = %q }
resource "file" "there" {
  host    = var.host
  path    = %q
  content = "{\"name\":\"there\",\"size\":1,\"id\":\"first\",\"secret\":\"s\",\"rule\":[]}"
}
data "test_thing" "there" {
  name       = "there"
  depends_on = [file.there]
}
`, m.made, providertest.Path(m.made, "there")))
	providertest.Link(t, m.dir)
	stdout, stderr := run(t, ExitError, "", "-chdir="+m.dir, "test", "-machine", "web=node1")
	wantContains(t, stdout, "a.hcl a: pass\n")
	wantContains(t, stdout, "a.hcl b: fail\nTests: 1 passed, 1 failed.\n")
	wantContains(t, stderr, "data.test_thing.there.id is \"first\"")
	m.wantNothingLeft(t, 6)
}
