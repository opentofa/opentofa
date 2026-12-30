// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource/resourcetest"
)

const localHost = "host \"me\" { connection = \"local\" }\n"

func TestDiscoverThenAdopt(t *testing.T) {
	resourcetest.New(t, "apt")
	for _, host := range []string{"me", "host.me"} {
		dir := configure(t, localHost)
		stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "discover", host, "-package", "tool")
		wantContains(t, stdout, "resource \"package\" \"tool\" {\n  host = host.me\n")
		wantContains(t, stderr, "Not declared: /etc/tool/gone.conf")
		wantContains(t, stderr, "Read the result before you keep it")
		wantNo(t, stdout, "Read the result")
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Errorf("got %v (%v), want nothing next to the configuration", entries, err)
		}
		overwrite(t, filepath.Join(dir, "tool.hcl"), stdout)
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
		wantContains(t, stdout, "Plan: 2 to adopt.\n")
		run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")

		stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "discover", host, "-package", "tool")
		wantContains(t, stderr, "Already managed: tool: package.tool")
		wantContains(t, stderr, "There is nothing to declare.")
		if stdout != "" {
			t.Errorf("got %q, want nothing", stdout)
		}
	}
}

func TestDiscoverInAModule(t *testing.T) {
	resourcetest.New(t, "apt")
	dir := configure(t, localHost)
	beside := t.TempDir()
	for out, source := range map[string]string{filepath.Join(dir, "web"): "./web", filepath.Join(beside, "db"): "../"} {
		stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "discover", "me", "-package", "tool", "-out", out)
		wantContains(t, stdout, "source = \""+source)
		wantContains(t, stderr, out+" is written")
		overwrite(t, filepath.Join(dir, "call.hcl"), stdout)
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
		wantContains(t, stdout, "Plan: 2 to adopt.\n")
		if err := os.Remove(filepath.Join(dir, "call.hcl")); err != nil {
			t.Fatal(err)
		}
		_, stderr = run(t, ExitError, "", "-chdir="+dir, "discover", "me", "-package", "tool", "-out", out)
		wantContains(t, stderr, "file exists")
	}
}

func TestDiscoverInAStack(t *testing.T) {
	resourcetest.New(t, "apt")
	unit := configure(t, "variable \"name\" {}\n"+localHost)
	stack := t.TempDir()
	path, err := filepath.Rel(stack, unit)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(stack, "stack.hcl"), "unit \"web\" {\n  source = \""+path+"\"\n  inputs = { name = \"a\" }\n}\n")
	_, stderr := run(t, ExitError, "", "-chdir="+stack, "discover", "me", "-package", "tool")
	wantContains(t, stderr, "is a stack: name one of its units with -unit: web")
	stdout, _ := run(t, ExitOK, "", "-chdir="+stack, "discover", "me", "-package", "tool", "-unit", "web")
	wantContains(t, stdout, "resource \"service\" \"tool\"")
}

func TestDiscoverDoesNotWaitForTheLock(t *testing.T) {
	resourcetest.New(t, "apt")
	dir := configure(t, localHost)
	saved, _, err := store(source{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := saved.Lock()
	if err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "discover", "me", "-package", "tool")
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverErrors(t *testing.T) {
	resourcetest.New(t, "apt")
	dir := configure(t, localHost)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "discover", "me", "-package", "nope")
	wantContains(t, stderr, "Cannot discover the package nope")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "discover", "web", "-package", "tool")
	wantContains(t, stderr, "host.web is not a host")
	for _, args := range [][]string{{}, {"-package", "tool"}, {""}} {
		_, stderr = run(t, ExitError, "", append([]string{"discover"}, args...)...)
		wantContains(t, stderr, "discover needs a host")
	}
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "discover", "me")
	wantContains(t, stderr, "discover needs the packages")
	run(t, ExitError, "", "-chdir="+dir, "discover", "me", "-package", "")
	stdout, _ := run(t, ExitOK, "", "discover", "-help")
	wantContains(t, stdout, "Usage: tofa")
	fakeSSH(t, `echo "$@" >&2; exit 255`)
	remote := configure(t, "host \"web\" { address = \"a\" }\n")
	_, stderr = run(t, ExitError, "", "-chdir="+remote, "discover", "web", "-package", "tool", "-ssh-config", "lab.conf")
	if !strings.Contains(stderr, "-F lab.conf") {
		t.Errorf("got %q", stderr)
	}
}
