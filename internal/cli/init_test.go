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

// attach gives the provider of the tests to a repository of GitHub whose name does not tell
// the one of the provider.
func attach(t *testing.T) (*registrytest.Server, *registrytest.Key) {
	t.Helper()
	server, release := publish(t)
	release.Name = "test"
	server.Attach("org/demo", "v1.0.0", server.Files(release))
	registryTransport = server.GitHub()
	return server, release.Key
}

func TestInitFromGitHub(t *testing.T) {
	server, key := attach(t)
	const declared = "providers {\n  test = { source = \"github.com/org/demo\", version = \"~> 1.0\" }\n}\n"
	dir := configure(t, declared+`provider "test" { dir = "`+t.TempDir()+`" }
resource "test_thing" "a" { name = "a" }
`)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan")
	wantContains(t, stderr, "is not installed: run tofa init")
	server.Asked()
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "init")
	wantContains(t, stderr, "trust \"github.com/org/demo\" {")
	wantContains(t, stderr, key.Fingerprint())
	wantContains(t, stderr, "tofa init -allow-unsigned=github.com/org/demo\n")

	if err := os.WriteFile(filepath.Join(dir, "org.asc"), []byte(key.Text()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "trust.hcl"), []byte("trust \"github.com/org\" {\n  keys = [\"./org.asc\"]\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init")
	wantContains(t, stdout, "github.com/org/demo//test 1.0.0: installed, signed by "+key.Fingerprint())
	server.Asked()
	saved := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", saved)
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %q, want no request", asked)
	}
	// Another computer has the plan, without the configuration nor the keys.
	t.Setenv(registry.CacheVariable, t.TempDir())
	if err := os.Remove(filepath.Join(dir, "org.asc")); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "init", "-plan="+saved)
	wantContains(t, stdout, "installed, with the hashes that are locked")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", saved)
	wantContains(t, stdout, "test_thing.a: create done")
	if server.GotCredentials() {
		t.Error("a request had credentials")
	}

	// The name of the repository accepts it without a key.
	stdout, _ = run(t, ExitOK, "", "-chdir="+configure(t, declared), "init", "-allow-unsigned", "github.com/org/demo")
	wantContains(t, stdout, "NOT VERIFIED")
	_, stderr = run(t, ExitError, "", "-chdir="+configure(t, declared), "init", "-allow-unsigned", "github.com/org/other")
	wantContains(t, stderr, "the configuration does not use github.com/org/other")
}

// The keys of a stack count for all its units.
func TestInitFromGitHubInAStack(t *testing.T) {
	_, key := attach(t)
	dir := t.TempDir()
	for path, text := range map[string]string{
		"stack.hcl":     "unit \"app\" { source = \"./app\" }\ntrust \"github.com/org/demo\" {\n  keys = [\"./org.asc\"]\n}\n",
		"org.asc":       key.Text(),
		"app/main.hcl":  "providers { test = { source = \"github.com/org/demo\" } }\nmodule \"m\" { source = \"./m\" }\n",
		"app/m/all.hcl": "providers { test = { source = \"github.com/org/demo\", version = \"< 2\" } }\n",
	} {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init")
	wantContains(t, stdout, "github.com/org/demo//test 1.0.0: installed, signed by ")
}
