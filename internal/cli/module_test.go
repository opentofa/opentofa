// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/module/moduletest"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// moduleFiles are those of a module that writes a file, in a repository.
func moduleFiles(text string) map[string]string {
	return map[string]string{
		"file/main.hcl": `variable "host" { type = host }
variable "path" { type = string }
resource "file" "a" {
  host    = var.host
  path    = var.path
  content = templatefile("../shared/text", { path = var.path })
}
action "command" "look" {
  host    = var.host
  command = "true"
}
output "path" { value = file.a.path }
`,
		"shared/text": text + " ${path}\n",
	}
}

// remoteModules starts a server with the repository org/modules, and gives the
// commands an empty cache.
func remoteModules(t *testing.T) (*moduletest.Server, *moduletest.Repository, *moduletest.SSH) {
	t.Helper()
	server, key := moduletest.NewServer(t), moduletest.NewSSH(t)
	repository := server.Repository("org/modules")
	repository.Tag("v1.0.0", repository.Commit(moduleFiles("one"), nil), key)
	t.Setenv(registry.CacheVariable, t.TempDir())
	return server, repository, key
}

const useModule = `host "me" { connection = "local" }
trust "github.com/org" { keys = ["./key.pub"] }
module "m" {
  source  = "github.com/org/modules//file"
  version = "~> 1.0"
  host    = host.me
  path    = "PATH"
}
output "path" { value = module.m.path }
`

func TestRemoteModules(t *testing.T) {
	server, repository, key := remoteModules(t)
	path := filepath.Join(t.TempDir(), "a")
	dir := configure(t, strings.Replace(useModule, "PATH", path, 1))
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	if err := os.Mkdir(filepath.Join(dir, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(dir, "tests", "a.hcl"), "run \"a\" {\n  assert { condition = module.m.path == \""+path+"\" }\n}\n")

	for _, command := range [][]string{{"validate", dir}, {"-chdir=" + dir, "test"}, {"-chdir=" + dir, "plan"}, {"-chdir=" + dir, "apply", "-auto-approve"}, {"-chdir=" + dir, "run", "module.m.action.command.look", "-auto-approve"}, {"-chdir=" + dir, "discover", "me", "-package", "x"}, {"-chdir=" + dir, "destroy", "-auto-approve"}} {
		stdout, stderr := run(t, ExitError, "", command...)
		wantContains(t, stdout+stderr, "it is not installed: run tofa init")
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "docs")
	wantContains(t, stdout, "- `m`, from `github.com/org/modules//file`, version `~> 1.0`\n")
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "init")
	wantContains(t, stdout, "github.com/org/modules v1.0.0: installed, the tag v1.0.0 signed by "+key.Fingerprint())
	wantContains(t, stdout, "The versions are in .tofa.lock.hcl")

	// From now on, there is no network.
	server.Asked()
	run(t, ExitOK, "", "validate", dir)
	run(t, ExitOK, "", "-chdir="+dir, "test")
	run(t, ExitOK, "", "-chdir="+dir, "init")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantText(t, path, "one "+path+"\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "output")
	wantContains(t, stdout, path)
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}

	// A new version only comes when it is asked.
	repository.Tag("v1.1.0", repository.Commit(moduleFiles("two"), nil), key)
	run(t, ExitOK, "", "-chdir="+dir, "init")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	run(t, ExitOK, "", "-chdir="+dir, "init", "-upgrade")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, "+two "+path)

	// A key that is no longer trusted, then files that were changed.
	overwrite(t, filepath.Join(dir, "key.pub"), moduletest.NewSSH(t).Public())
	for _, command := range [][]string{{"validate", dir}, {"-chdir=" + dir, "plan"}, {"-chdir=" + dir, "apply", "-auto-approve"}, {"-chdir=" + dir, "destroy", "-auto-approve"}, {"-chdir=" + dir, "init"}} {
		_, stderr := run(t, ExitError, "", command...)
		wantContains(t, stderr, "It is not one of the keys that are trusted")
	}
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	found, err := filepath.Glob(filepath.Join(os.Getenv(registry.CacheVariable), "modules", "github.com", "org", "modules@", "v1.1.0", "*", "files", "shared", "text"))
	if err != nil || len(found) != 1 {
		t.Fatalf("got %v and %v", found, err)
	}
	overwrite(t, found[0], "altered")
	for _, command := range [][]string{{"validate", dir}, {"-chdir=" + dir, "plan"}, {"-chdir=" + dir, "apply", "-auto-approve"}, {"-chdir=" + dir, "destroy", "-auto-approve"}} {
		_, stderr := run(t, ExitError, "", command...)
		wantContains(t, strings.Join(strings.Fields(stderr), " "), "they were changed. Run tofa init")
	}
	wantText(t, path, "two "+path+"\n")
	run(t, ExitOK, "", "-chdir="+dir, "init")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "module.m.file.a: delete done")
}

func TestUnsignedModules(t *testing.T) {
	_, repository, _ := remoteModules(t)
	repository.Ref("refs/tags/v1.0.0", repository.Commit(moduleFiles("one"), nil))
	dir := configure(t, strings.Replace(strings.Replace(useModule, "PATH", "/a", 1), "trust ", "#", 1))
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "init")
	wantContains(t, stderr, "\n  tofa init -allow-unsigned=github.com/org/modules\n")
	if _, err := os.Stat(filepath.Join(dir, registry.LockFile)); !os.IsNotExist(err) {
		t.Errorf("got %v, want no lock file", err)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-allow-unsigned", "github.com/Org/modules")
	wantContains(t, stdout, "NOT VERIFIED")
	run(t, ExitOK, "", "validate", dir)

	_, stderr = run(t, ExitError, "", "-chdir="+dir, "init", "-allow-unsigned", "github.com/org/other")
	wantContains(t, stderr, "the configuration does not use github.com/org/other, which -allow-unsigned names")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "init", "-allow-unsigned", "github.com/org")
	wantContains(t, stderr, "does not use github.com/org,")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "init", "-allow-unsigned", "https://github.com/org/modules")
	wantContains(t, stderr, "nor the name of a repository of modules")
}

// TestModuleWithAProvider installs both, each one kept in the same file.
func TestModuleWithAProvider(t *testing.T) {
	providers, _ := publish(t)
	_, repository, key := remoteModules(t)
	repository.Tag("v1.1.0", repository.Commit(map[string]string{"file/main.hcl": `providers { test = { source = "` + providers.Host() + `/org/test", version = "1.0.0" } }
resource "test_thing" "a" { name = "a" }
`}, nil), key)
	dir := configure(t, `trust "github.com/org/modules" { keys = ["./key.pub"] }
provider "test" { dir = "`+t.TempDir()+`" }
providers { test = { source = "`+providers.Host()+`/org/test" } }
module "m" { source = "github.com/org/modules//file?ref=v1.1.0" }
`)
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init")
	wantContains(t, stdout, "/org/test 1.0.0: installed")
	wantContains(t, stdout, "github.com/org/modules v1.1.0: installed")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, "module.m.test_thing.a: create done")
	locked, err := registry.ReadLocked(dir)
	if err != nil || len(locked.Modules) != 1 || len(locked.Providers) != 1 {
		t.Errorf("got %+v and %v", locked, err)
	}
	// A provider that cannot be installed leaves the file as it was.
	before, err := os.ReadFile(filepath.Join(dir, registry.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, strings.Replace(`trust "github.com/org/modules" { keys = ["./key.pub"] }
providers { test = { source = "HOST/org/other" } }
module "m" { source = "github.com/org/modules//file?ref=v1.0.0" }
`, "HOST", providers.Host(), 1))
	run(t, ExitError, "", "-chdir="+dir, "init")
	wantText(t, filepath.Join(dir, registry.LockFile), string(before))
}

// TestSavedPlanOfARemoteModule applies a plan without the module, which changed
// since.
func TestSavedPlanOfARemoteModule(t *testing.T) {
	server, _, key := remoteModules(t)
	path := filepath.Join(t.TempDir(), "a")
	dir := configure(t, strings.Replace(useModule, "PATH", path, 1))
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitError, "", "-chdir="+dir, "plan", "-out", planFile)
	run(t, ExitOK, "", "-chdir="+dir, "init")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)

	t.Setenv(registry.CacheVariable, t.TempDir())
	for _, name := range []string{registry.LockFile, "key.pub"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	server.Asked()
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-plan="+planFile)
	wantContains(t, stdout, "no remote module to install")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "Changes applied: 1.")
	wantText(t, path, "one "+path+"\n")
	if asked := server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}
	if _, err := os.Stat(filepath.Join(dir, registry.LockFile)); !os.IsNotExist(err) {
		t.Errorf("got %v, want init to leave the configuration", err)
	}
}

// TestRemoteModulesOfAStack has units that trust the keys of their stack.
func TestRemoteModulesOfAStack(t *testing.T) {
	_, _, key := remoteModules(t)
	parent, files := t.TempDir(), t.TempDir()
	unit := strings.Replace(strings.Replace(useModule, `"PATH"`, "var.path", 1), "trust ", "variable \"path\" {}\n#", 1)
	stack := `trust "github.com/org" { keys = ["./keys/org.pub"] }
unit "a" {
  source = "../unit"
  inputs = { path = "` + files + `/a" }
}
unit "b" {
  source = "../unit"
  inputs = { path = "${unit.a.path}b" }
}
`
	for name, text := range map[string]string{"unit/main.hcl": unit, "prod/stack.hcl": stack, "prod/keys/org.pub": key.Public()} {
		if err := os.MkdirAll(filepath.Join(parent, filepath.Dir(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		overwrite(t, filepath.Join(parent, name), text)
	}
	prod := filepath.Join(parent, "prod")
	_, stderr := run(t, ExitError, "", "validate", prod)
	wantContains(t, stderr, "run tofa init")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "init")
	wantContains(t, stdout, "Same configuration as a former unit.")
	run(t, ExitOK, "", "validate", prod)
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	wantText(t, files+"/ab", "one "+files+"/ab\n")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-unit", "b", "-out", planFile)
	run(t, ExitOK, "", "-chdir="+prod, "apply", planFile)

	// The unit alone trusts nobody.
	_, stderr = run(t, ExitError, "", "validate", filepath.Join(parent, "unit"))
	wantContains(t, stderr, "no key is trusted for github.com/org/modules")
	// What a unit declares itself counts too, when it is more precise.
	overwrite(t, filepath.Join(parent, "unit", "trust.hcl"), "trust \"github.com/org/modules\" { keys = [\"./other.pub\"] }\n")
	overwrite(t, filepath.Join(parent, "unit", "other.pub"), moduletest.NewSSH(t).Public())
	_, stderr = run(t, ExitError, "", "validate", prod)
	wantContains(t, stderr, "It is not one of the keys that are trusted for github.com/org/modules,")
	overwrite(t, filepath.Join(parent, "unit", "other.pub"), key.Public())
	run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve")
}

// TestModuleWithoutAccess cannot reach a private repository: init tells it, and
// does not wait for a password.
func TestModuleWithoutAccess(t *testing.T) {
	server, _, key := remoteModules(t)
	server.Handle("/org/modules/info/refs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	})
	dir := configure(t, strings.Replace(useModule, "PATH", "/a", 1))
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "init")
	wantContains(t, stderr, "git ls-remote https://github.com/org/modules")
	wantContains(t, stderr, "main.hcl line 4")
}

func TestGet(t *testing.T) {
	_, repository, key := remoteModules(t)
	dir := configure(t, strings.Replace(useModule, "PATH", "/a", 1)+`providers {
  random = { source = "hashicorp/random", version = "~> 3.7" }
}
`)
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	lock := filepath.Join(dir, registry.LockFile)
	// The lock of the provider stays, and no registry is asked.
	overwrite(t, lock, "provider \"registry.opentofu.org/hashicorp/random\" {\n  version = \"3.7.2\"\n  hashes  = [\"h1:a\"]\n}\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "get")
	wantContains(t, stdout, "github.com/org/modules v1.0.0: installed")
	text, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	wantContains(t, string(text), `module "github.com/org/modules" "v1.0.0"`)
	wantContains(t, string(text), `"h1:a"`)

	repository.Tag("v1.1.0", repository.Commit(moduleFiles("two"), nil), key)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "get")
	wantContains(t, stdout, "v1.0.0: already installed")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "get", "-update")
	wantContains(t, stdout, "v1.1.0: installed")

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "get", "-allow-unsigned", "github.com/org/other")
	wantContains(t, stderr, "does not use github.com/org/other")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "get", "-allow-unsigned", "hashicorp/random")
	wantContains(t, stderr, "does not use hashicorp/random")
	run(t, ExitOK, "", "-chdir="+dir, "get", "-var", "a=b")
	run(t, ExitError, "", "get", lock)
	stdout, _ = run(t, ExitOK, "", "-chdir="+configure(t, "locals {}\n"), "get")
	wantContains(t, stdout, "no remote module to install")
}

// TestInitFromModule starts a configuration with a copy of a module.
func TestInitFromModule(t *testing.T) {
	remoteModules(t)
	module := configure(t, "output \"a\" { value = file(\"files/a.txt\") }\n")
	if err := os.Mkdir(filepath.Join(module, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(module, "files", "a.txt"), "text")
	for _, hidden := range []string{".git", ".tofa"} {
		if err := os.Mkdir(filepath.Join(module, hidden), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-from-module="+module)
	wantContains(t, stdout, "Copied from "+module)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, `a: "text"`)
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no directory of git", err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "init", "-from-module="+module)
	wantContains(t, stderr, "already has one")

	// No file is replaced, and nothing is copied in itself.
	other := t.TempDir()
	overwrite(t, filepath.Join(other, "files"), "mine")
	run(t, ExitError, "", "-chdir="+other, "init", "-from-module="+module)
	wantText(t, filepath.Join(other, "files"), "mine")
	other = t.TempDir()
	if err := os.Mkdir(filepath.Join(other, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(other, "files", "a.txt"), "mine")
	run(t, ExitError, "", "-chdir="+other, "init", "-from-module="+module)
	wantText(t, filepath.Join(other, "files", "a.txt"), "mine")
	_, stderr = run(t, ExitError, "", "-chdir="+filepath.Join(module, "files"), "init", "-from-module="+module)
	wantContains(t, stderr, "copied in itself")

	remote := t.TempDir()
	source := "github.com/org/modules//file?ref=v1.0.0"
	run(t, ExitError, "", "-chdir="+remote, "init", "-from-module="+source)
	stdout, _ = run(t, ExitOK, "", "-chdir="+remote, "init", "-from-module="+source, "-allow-unsigned=github.com/org/modules")
	wantContains(t, stdout, "Copied from github.com/org/modules@v1.0.0")
	if _, err := os.Stat(filepath.Join(remote, "main.hcl")); err != nil {
		t.Error(err)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+t.TempDir(), "init", "-allow-unsigned=github.com/org/modules", "-from-module=github.com/org/modules//none?ref=v1.0.0")
	wantContains(t, stderr, "github.com/org/modules@v1.0.0 has no none")
	run(t, ExitError, "", "-chdir="+t.TempDir(), "init", "-from-module=nothing")
}

func TestInitKeepsTheVersions(t *testing.T) {
	_, repository, key := remoteModules(t)
	dir := configure(t, strings.Replace(useModule, "PATH", "/a", 1))
	overwrite(t, filepath.Join(dir, "key.pub"), key.Public())
	at := "-chdir=" + dir
	_, stderr := run(t, ExitError, "", at, "init", "-get=false")
	wantContains(t, stderr, "tofa init")
	_, stderr = run(t, ExitError, "", at, "init", "-lockfile=readonly")
	wantContains(t, stderr, "-lockfile=readonly refuses it")
	wantAbsent(t, filepath.Join(dir, registry.LockFile))
	run(t, ExitOK, "", at, "init")
	repository.Tag("v1.1.0", repository.Commit(moduleFiles("two"), nil), key)
	run(t, ExitOK, "", at, "init", "-lockfile=readonly")
	run(t, ExitOK, "", at, "init", "-get=false")
	text, err := os.ReadFile(filepath.Join(dir, registry.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	wantContains(t, string(text), "v1.0.0")
	run(t, ExitError, "", at, "init", "-lockfile=readonly", "-upgrade")
	run(t, ExitError, "", at, "init", "-lockfile=other")
}
