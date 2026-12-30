// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	appPackage = "resource \"package\" \"app\" {\n  host = host.me\n  name = \"app\"\n}\n"
	libPackage = "resource \"package\" \"lib\" {\n  host = host.me\n  name = \"lib\"\n}\n"
)

func (s server) wantInstalled(name string, want bool) {
	s.Helper()
	if _, err := os.Stat(filepath.Join(s.dir, name)); (err == nil) != want {
		s.Errorf("%s: got installed %t, want %t", name, err == nil, want)
	}
}

func TestDependencyIsRemovedWithItsPackage(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.want(nil, webPackage)
	plan := s.want([]string{"package.web: delete"})
	s.wantShown(plan, "unless something else needs it: lib")
	s.apply(plan)
	s.wantInstalled("lib", false)
}

func TestDependencyThatWasThereIsKept(t *testing.T) {
	s := newServer(t)
	s.put("lib", "1.0\n")
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.apply(s.want([]string{"package.web: delete"}))
	s.wantInstalled("lib", true)
}

func TestDependencyDrift(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.put("lib", "1.1\n")
	plan := s.want([]string{"package.web: refresh"}, webPackage)
	s.wantShown(plan, "lib, that came with it: 1.0 -> 1.1")
	s.apply(plan)
	s.want(nil, webPackage)

	s.check(os.Remove(filepath.Join(s.dir, "lib")))
	plan = s.want([]string{"package.web: refresh"}, webPackage)
	s.wantShown(plan, "lib, that came with it: 1.1 -> (none)")
	s.apply(plan)
	s.want(nil, webPackage)
}

func TestSharedDependencyChangesHands(t *testing.T) {
	s := newServer(t)
	// lib comes with the first one, and the second one needs it too.
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.apply(s.want([]string{"package.app: create"}, webPackage, appPackage))
	s.apply(s.want([]string{"package.web: delete"}, appPackage))
	s.wantInstalled("lib", true)
	s.want(nil, appPackage)
	s.apply(s.want([]string{"package.app: delete"}))
	s.wantInstalled("lib", false)
}

func TestReplacedPackageKeepsTheDependency(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	other := strings.Replace(webPackage, "name = \"web\"", "name = \"app\"", 1)
	s.apply(s.want([]string{"package.web: replace"}, other))
	s.wantInstalled("version", false)
	s.wantInstalled("lib", true)
	s.want(nil, other)
	s.apply(s.want([]string{"package.web: delete"}))
	s.wantInstalled("lib", false)
}

func TestDeclaredDependency(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.apply(s.want([]string{"package.lib: adopt"}, webPackage, libPackage))
	// It stays as long as it is declared.
	s.apply(s.want([]string{"package.web: delete"}, libPackage))
	s.wantInstalled("lib", true)
	s.apply(s.want([]string{"package.lib: delete"}))
	s.wantInstalled("lib", false)
}

func TestDeclaredDependencyIsRemovedWithItsPackage(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, webPackage))
	s.apply(s.want([]string{"package.lib: adopt"}, webPackage, libPackage))
	// Without lib, web still needs it: it is only forgotten.
	s.apply(s.want([]string{"package.lib: forget"}, webPackage))
	s.wantInstalled("lib", true)
	s.apply(s.want([]string{"package.lib: adopt"}, webPackage, libPackage))

	plan, diags := Destroy(s.load(), s.store, s.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	s.apply(plan)
	s.check(plan.Close())
	s.wantInstalled("version", false)
	s.wantInstalled("lib", false)
}
