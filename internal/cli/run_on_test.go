// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// published is a published provider that runs on a machine.
type published struct {
	*testing.T
	dir, objects, host string
}

func publishOnMachine(t *testing.T) *published {
	t.Helper()
	agents = transporttest.Agents(t)
	t.Cleanup(func() { agents = nil })
	server := registrytest.NewServer(t)
	server.Publish(registrytest.Release{
		Name: "org/test", Version: "1.0.0", Platforms: []string{registry.ThisPlatform.String(), "linux_" + otherProcessor()},
		Program: []byte("#!/bin/sh\nexec '" + providertest.Program(t) + "'\n"), Key: registrytest.NewKey(t, time.Hour, 0),
	})
	registryTransport = server.Transport()
	t.Cleanup(func() { registryTransport = nil })
	t.Setenv(registry.CacheVariable, t.TempDir())
	p := &published{T: t, dir: configure(t, ""), objects: t.TempDir(), host: server.Host()}
	p.write("web", 1)
	return p
}

func otherProcessor() string {
	if runtime.GOARCH == "arm64" {
		return "amd64"
	}
	return "arm64"
}

// write writes the configuration, whose object has a size.
func (p *published) write(host string, size int) {
	p.Helper()
	rewrite(p.T, p.dir, fmt.Sprintf(`providers {
  test = { source = "%s/org/test" }
}
host "server" { address = %q }
provider "test" {
  run_on = host.server
  dir    = %q
}
resource "test_thing" "a" {
  name = "a"
  size = %d
}
`, p.host, host, p.objects, size))
}

// words returns a text without its lines, which are cut to the width of a terminal.
func words(text string) string { return strings.Join(strings.Fields(text), " ") }

func TestProviderOnAMachine(t *testing.T) {
	ssh := transporttest.Install(t)
	p := publishOnMachine(t)
	run(t, ExitOK, "", "-chdir="+p.dir, "init")
	stdout, stderr := run(t, ExitOK, "", "-chdir="+p.dir, "apply", "-auto-approve", "-ssh-config", "/lab")
	wantContains(t, stdout, "test_thing.a on server: create")
	wantContains(t, stderr, `Sending the provider "test" to host.server: linux_`)
	ssh.WantNothingLeft(t, 1)
	for _, arguments := range ssh.Started(t) {
		if i := slices.Index(arguments, "-F"); i < 0 || arguments[i+1] != "/lab" {
			t.Errorf("got %q, want the configuration given to ssh", arguments)
		}
	}

	p.write("web", 2)
	file := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+p.dir, "plan", "-out", file)
	stdout, _ = run(t, ExitOK, "", "-chdir="+p.dir, "apply", file)
	wantContains(t, stdout, "test_thing.a: update done")
	ssh.WantNothingLeft(t, 3)

	// The object stays, and the state forgets it.
	if err := os.RemoveAll(filepath.Join(p.dir, ".tofa")); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+p.dir, "import", "test_thing.a", "a")
	wantContains(t, stdout, "test_thing.a: imported")
	stdout, _ = run(t, ExitOK, "", "-chdir="+p.dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "test_thing.a: delete done")
	ssh.WantNothingLeft(t, 5)
}

// TestNoCommandReachesTheMachineToCheck checks and tests a configuration, and
// describes it, without the machine of its provider.
func TestNoCommandReachesTheMachineToCheck(t *testing.T) {
	ssh := transporttest.Install(t)
	p := publishOnMachine(t)
	p.write(transporttest.Unreachable, 1)
	run(t, ExitOK, "", "-chdir="+p.dir, "init")
	run(t, ExitOK, "", "validate", p.dir)
	run(t, ExitOK, "", "-chdir="+p.dir, "docs")
	if err := os.Mkdir(filepath.Join(p.dir, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	rewrite(t, filepath.Join(p.dir, "tests"), "run \"name\" {\n  assert { condition = test_thing.a.name == \"a\" }\n}\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+p.dir, "test")
	wantContains(t, stdout, "1 passed")
	ssh.WantNothingLeft(t, 0)
	stdout, _ = run(t, ExitError, "", "-chdir="+p.dir, "plan")
	wantContains(t, words(stdout), "host.server: unreachable ssh: connect to host")
	wantContains(t, stdout, `test_thing.a is set aside: its provider "test" runs on host.server`)
	ssh.WantNothingLeft(t, 1)
}

// TestInitForAMachine installs a provider for a machine that has another processor
// than this computer.
func TestInitForAMachine(t *testing.T) {
	ssh := transporttest.Install(t)
	p := publishOnMachine(t)
	uname := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[otherProcessor()]
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uname"), []byte("#!/bin/sh\necho Linux "+uname+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	both := transporttest.Agents(t)
	both["agents/tofa-agent_linux_"+otherProcessor()+".gz"] = both["agents/tofa-agent_linux_"+runtime.GOARCH+".gz"]
	agents = both
	other := "linux_" + otherProcessor()

	run(t, ExitOK, "", "-chdir="+p.dir, "init")
	_, stderr := run(t, ExitError, "", "-chdir="+p.dir, "plan")
	wantContains(t, words(stderr), "/org/test 1.0.0 is not installed for "+other+": run tofa init -platform="+other)
	stdout, _ := run(t, ExitOK, "", "-chdir="+p.dir, "init", "-platform", other)
	wantContains(t, stdout, "/org/test 1.0.0 for "+other+": installed, signed by ")
	run(t, ExitOK, "", "-chdir="+p.dir, "apply", "-auto-approve")
	ssh.WantNothingLeft(t, 2)

	// A program that is not the one of the lock file is not sent.
	programs, err := filepath.Glob(filepath.Join(os.Getenv(registry.CacheVariable), "providers", "*", "*", "*", "*", other, "terraform-provider-test_*"))
	if err != nil || len(programs) != 1 {
		t.Fatalf("got %v and %v, want one program", programs, err)
	}
	if err := os.WriteFile(programs[0], []byte("#!/bin/sh\necho changed\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+p.dir, "plan")
	wantContains(t, words(stderr), "it was changed")
	wantContains(t, words(stderr), "Run tofa init -platform="+other)
	if strings.Contains(stderr, "Sending") {
		t.Errorf("got %q, want nothing sent", stderr)
	}
	ssh.WantNothingLeft(t, 3)
}

func TestPlatformsOfInit(t *testing.T) {
	p := publishOnMachine(t)
	_, stderr := run(t, ExitError, "", "-chdir="+p.dir, "init", "-platform", "../linux")
	wantContains(t, stderr, `"../linux" is not a platform such as linux_arm64`)
	rewrite(t, p.dir, `providers { test = { source = "`+p.host+`/org/test" } }`)
	stdout, _ := run(t, ExitOK, "", "-chdir="+p.dir, "init", "-platform", "linux_"+otherProcessor())
	wantContains(t, stdout, "No published provider runs on a machine: -platform changed nothing.")
}
