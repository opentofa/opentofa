// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

// publish starts a registry that has the provider of the tests, and gives the
// commands an empty cache.
func publish(t *testing.T) (*registrytest.Server, registrytest.Release) {
	t.Helper()
	program, err := os.ReadFile(providertest.Program(t))
	if err != nil {
		t.Fatal(err)
	}
	server := registrytest.NewServer(t)
	release := registrytest.Release{
		Name: "org/test", Version: "1.0.0", Platforms: []string{registry.ThisPlatform.String()}, Program: program, Key: registrytest.NewKey(t, time.Hour, 0),
	}
	server.Publish(release)
	registryTransport = server.Transport()
	t.Cleanup(func() { registryTransport = nil })
	t.Setenv(registry.CacheVariable, t.TempDir())
	return server, release
}

func TestInit(t *testing.T) {
	server, _ := publish(t)
	source := `source = "` + server.Host() + `/org/test"`
	dir := configure(t, `providers {
  test = { `+source+`, version = "~> 1.0" }
}
provider "test" { dir = "`+t.TempDir()+`" }
resource "test_thing" "a" { name = "a" }
module "m" { source = "./m" }
`)
	module := filepath.Join(dir, "m", "main.hcl")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const thing = "\nresource \"test_thing\" \"b\" { name = \"b\" }\n"
	write(module, "providers { test = { "+source+`, version = "< 2.0.0" } }`+thing)
	write(filepath.Join(dir, "tests", "a.hcl"), `run "a" {
  assert { condition = test_thing.a.name == "a" }
}
`)

	// No command downloads anything but init.
	server.Asked()
	for _, command := range []string{"validate", "plan", "test"} {
		stdout, stderr := run(t, ExitError, "", "-chdir="+dir, command)
		wantContains(t, stdout+stderr, "is not installed: run tofa init")
	}
	run(t, ExitOK, "", "-chdir="+dir, "docs")
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}

	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init")
	wantContains(t, stdout, "/org/test 1.0.0: installed, signed by ")
	wantContains(t, stdout, "The versions are in .tofa.lock.hcl")
	server.Asked()
	run(t, ExitOK, "", "validate", dir)
	run(t, ExitOK, "", "-chdir="+dir, "test")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, "Changes applied: 2.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "module.m.test_thing.b: delete done")
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}

	// The provider that runs must fit the module too.
	write(module, "providers { test = { "+source+`, version = "2.0.0" } }`+thing)
	_, stderr := run(t, ExitError, "", "validate", dir)
	wantContains(t, stderr, "does not fit 2.0.0")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "init", "-upgrade")
	wantContains(t, stderr, "no version fits")
	wantContains(t, stderr, "m/main.hcl:1")
}

// TestChangedProviderIsNotStarted changes the program of a provider in the
// cache: the new one must not run.
func TestChangedProviderIsNotStarted(t *testing.T) {
	server, _ := publish(t)
	dir := configure(t, `providers { test = { source = "`+server.Host()+`/org/test" } }`)
	run(t, ExitOK, "", "-chdir="+dir, "init")
	programs, err := filepath.Glob(filepath.Join(os.Getenv(registry.CacheVariable), "providers", "*", "*", "*", "*", "*", "terraform-provider-test_*"))
	if err != nil || len(programs) != 1 {
		t.Fatalf("got %v and %v, want one program", programs, err)
	}
	started := filepath.Join(t.TempDir(), "started")
	if err := os.Remove(programs[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(programs[0], []byte("#!/bin/sh\ntouch "+started+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"validate", "plan", "apply"} {
		_, stderr := run(t, ExitError, "", "-chdir="+dir, command)
		// The text is cut into lines.
		wantContains(t, strings.Join(strings.Fields(stderr), " "), "it was changed")
	}
	if _, err := os.Stat(started); !os.IsNotExist(err) {
		t.Errorf("got %v, want the program not to run", err)
	}
}

func TestInitOptions(t *testing.T) {
	server, release := publish(t)
	release.Version, release.Key = "1.1.0", nil
	server.Publish(release)
	name := server.Host() + "/org/test"
	dir := configure(t, `providers { test = { source = "`+name+`" } }`)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "init")
	wantContains(t, stderr, "use tofa init -allow-unsigned="+name)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-allow-unsigned", name)
	wantContains(t, stdout, "NOT SIGNED")

	_, stderr = run(t, ExitUsage, "", "-chdir="+dir, "init", "-allow-unsigned", "test")
	wantContains(t, stderr, `"test" is not the address of a published provider`)
	_, stderr = run(t, ExitUsage, "", "-chdir="+dir, "init", "-var", "a=b")
	wantContains(t, stderr, "init has no -var")
	_, stderr = run(t, ExitError, "", "-chdir="+configure(t, `providers { test = {} }`), "init")
	wantContains(t, stderr, "A provider needs a source.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+configure(t, `providers { test = { source = "./program" } }`), "init")
	wantContains(t, stdout, "no published provider")
}
