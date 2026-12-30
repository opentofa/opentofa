// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

const otherPlatform = "plan9_mips"

// publishFor publishes a provider for this platform and for another one, and returns
// a configuration that uses it.
func publishFor(t *testing.T) (server *registrytest.Server, dir string) {
	t.Helper()
	server = registrytest.NewServer(t)
	server.Publish(registrytest.Release{
		Name: "org/test", Version: "1.0.0", Platforms: []string{registry.ThisPlatform.String(), otherPlatform},
		Program: []byte("#!/bin/sh\nexec '" + providertest.Program(t) + "'\n"), Key: registrytest.NewKey(t, time.Hour, 0),
	})
	registryTransport = server.Transport()
	t.Cleanup(func() { registryTransport = nil })
	t.Setenv(registry.CacheVariable, t.TempDir())
	dir = configure(t, `providers {
  test  = { source = "`+server.Host()+`/org/test", version = "~> 1.0" }
  local = { source = "./terraform-provider-test" }
}
module "m" { source = "./m" }
`)
	providertest.Link(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "m"), 0o700); err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(dir, "m", "main.hcl"), `providers { test = { source = "`+server.Host()+`/org/test" } }`)
	return server, dir
}

func TestProviders(t *testing.T) {
	server, dir := publishFor(t)
	name := server.Host() + "/org/test"
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "providers")
	want := "Providers of the configuration:\n.\n├── provider.local: the program terraform-provider-test\n├── provider.test: " + name + " ~> 1.0, not installed\n└── module.m\n    └── provider.test: " + name + ", not installed\n"
	if stdout != want {
		t.Errorf("got\n%s\nwant\n%s", stdout, want)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "providers", "schema")
	wantContains(t, stderr, "is not installed: run tofa init")
	run(t, ExitOK, "", "-chdir="+dir, "init")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "providers")
	wantContains(t, stdout, "~> 1.0, 1.0.0 is locked")

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "providers", "schema", "-json")
	got := decoded[struct {
		Schemas map[string]struct {
			Provider  json.RawMessage
			Resources map[string]json.RawMessage `json:"resource_schemas"`
		} `json:"provider_schemas"`
	}](t, stdout)
	for _, one := range []string{name, "terraform-provider-test"} {
		if got.Schemas[one].Provider == nil || got.Schemas[one].Resources["test_thing"] == nil {
			t.Errorf("%s: got %.300s", one, stdout)
		}
	}
	run(t, ExitUsage, "", "-chdir="+dir, "providers", "-var", "a=b")
	run(t, ExitUsage, "", "-chdir="+dir, "providers", "schema", "-var", "a=b")
}

func TestProvidersLock(t *testing.T) {
	server, dir := publishFor(t)
	name := server.Host() + "/org/test"
	stdout, _ := run(t, ExitOK, "", "-chdir", dir, "providers", "lock", "-platform", registry.ThisPlatform.String(), "-platform", otherPlatform, name)
	wantContains(t, stdout, name+" 1.0.0 for "+otherPlatform+": checked, signed by ")
	locks, err := registry.ReadLocks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if lock := locks[name]; lock == nil || lock.Version != "1.0.0" || len(lock.Hashes) < 3 {
		t.Errorf("got %+v, want the hashes of both platforms", lock)
	}
	if left, err := filepath.Glob(filepath.Join(os.Getenv(registry.CacheVariable), "*")); err != nil || len(left) > 0 {
		t.Errorf("got %q in the cache and %v, want nothing", left, err)
	}
	_, stderr := run(t, ExitError, "", "-chdir", dir, "providers", "lock", "org/other")
	wantContains(t, stderr, "the configuration does not use org/other")
	run(t, ExitUsage, "", "-chdir", dir, "providers", "lock", "not an address")
	run(t, ExitUsage, "", "-chdir", dir, "providers", "lock", "-platform", "linux")
	stdout, _ = run(t, ExitOK, "", "-chdir", configure(t, "locals {}\n"), "providers", "lock")
	wantContains(t, stdout, "no published provider")
}

func TestProvidersMirror(t *testing.T) {
	server, dir := publishFor(t)
	target := t.TempDir()
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "providers", "mirror", "-platform", otherPlatform, "-platform", registry.ThisPlatform.String(), target)
	wantContains(t, stdout, "1.0.0: copied, signed by ")
	wantContains(t, stdout, registry.CacheVariable+"="+target+" tofa init")

	// The registry is not needed any more.
	server.Asked()
	t.Setenv(registry.CacheVariable, target)
	run(t, ExitOK, "", "-chdir="+dir, "init")
	run(t, ExitOK, "", "-chdir="+dir, "providers", "schema")
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %q, want no request", asked)
	}
	run(t, ExitUsage, "", "providers", "mirror")
}

// The signature of a release of GitHub is checked for these commands too.
func TestProvidersLockFromGitHub(t *testing.T) {
	server, key := attach(t)
	const declared = "providers { test = { source = \"github.com/org/demo\" } }\n"
	dir := configure(t, declared)
	for _, command := range [][]string{{"providers", "lock"}, {"providers", "mirror", t.TempDir()}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir", dir}, command...)...)
		wantContains(t, stderr, "no key is trusted for github.com/org/demo")
	}
	stdout, _ := run(t, ExitOK, "", "-chdir", dir, "providers", "lock", "-allow-unsigned", "github.com/org/demo", "github.com/org/demo")
	wantContains(t, stdout, "NOT VERIFIED")

	overwrite(t, filepath.Join(dir, "org.asc"), key.Text())
	overwrite(t, filepath.Join(dir, "main.hcl"), declared+"trust \"github.com/org/demo\" {\n  keys = [\"./org.asc\"]\n}\n")
	if err := os.Remove(filepath.Join(dir, ".tofa.lock.hcl")); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir", dir, "providers", "lock", "github.com/org/demo")
	wantContains(t, stdout, "github.com/org/demo//test 1.0.0: checked, signed by "+key.Fingerprint())
	if server.GotCredentials() {
		t.Error("a request had credentials")
	}
}
