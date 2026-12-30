// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LockFile)
	if err := (Locks{}).Write(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("got %v, want no file when there is nothing to lock", err)
	}
	locks := Locks{
		"registry.opentofu.org/a/b": {Address: "registry.opentofu.org/a/b", Version: "1.0.0", Constraints: "~> 1.0", SignedBy: "ABCD", Hashes: []string{"h1:x/+=", "zh:00"}},
		"example.com/a/b":           {Address: "example.com/a/b", Version: "2.0.0-rc1", Unsigned: true, Hashes: []string{"zh:01"}},
	}
	if err := locks.Write(dir); err != nil {
		t.Fatal(err)
	}
	read, err := ReadLocks(dir)
	if err != nil || !reflect.DeepEqual(read, locks) {
		t.Errorf("got %v and %v", read, err)
	}
	const want = `# Written by "tofa init": the versions of the providers and their hashes.
# Commit this file.

provider "example.com/a/b" {
  version  = "2.0.0-rc1"
  unsigned = true
  hashes = [
    "zh:01",
  ]
}

provider "registry.opentofu.org/a/b" {
  version     = "1.0.0"
  constraints = "~> 1.0"
  signed_by   = "ABCD"
  hashes = [
    "h1:x/+=",
    "zh:00",
  ]
}
`
	if text, err := os.ReadFile(path); err != nil || string(text) != want {
		t.Errorf("got %v and:\n%s", err, text)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("got %v and %v, want only the file", entries, err)
	}
}

// TestLocksOfModules adds modules to a file that has a provider: what is about
// the provider stays as it was.
func TestLocksOfModules(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LockFile)
	provider := &Lock{Address: "example.com/a/b", Version: "1.0.0", Hashes: []string{"zh:01"}}
	if err := (Locks{provider.Address: provider}).Write(dir); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	modules := []*ModuleLock{
		{Repository: "github.com/org/modules", Ref: "v1.2.3", Commit: "0123", Constraints: []string{"> 1.0", "~> 1.2"}, SignedBy: "SHA256:x", Hash: "h1:x="},
		{Repository: "github.com/org/modules", Ref: "v2.0.0", Commit: "4567", Unsigned: true, Hash: "h1:y="},
	}
	err = Update(t.Context(), dir, func(locked *Locked) error {
		locked.Modules = []*ModuleLock{modules[1], modules[0]}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = `# Written by "tofa init": the versions of the providers and of the modules and their hashes.
# Commit this file.

module "github.com/org/modules" "v1.2.3" {
  commit      = "0123"
  constraints = ["> 1.0", "~> 1.2"]
  signed_by   = "SHA256:x"
  hash        = "h1:x="
}

module "github.com/org/modules" "v2.0.0" {
  commit   = "4567"
  unsigned = true
  hash     = "h1:y="
}
`
	_, blocks, _ := strings.Cut(string(before), "file.\n")
	if text, err := os.ReadFile(path); err != nil || string(text) != want+blocks {
		t.Errorf("got %v and:\n%s", err, text)
	}
	read, err := ReadLocked(dir)
	if err != nil || !reflect.DeepEqual(read, Locked{Providers: Locks{provider.Address: provider}, Modules: modules}) {
		t.Errorf("got %+v and %v", read, err)
	}

	// Without the modules, the file is the one of before, to the last byte.
	err = Update(t.Context(), dir, func(locked *Locked) error {
		locked.Modules = nil
		return nil
	})
	if text, readErr := os.ReadFile(path); err != nil || readErr != nil || string(text) != string(before) {
		t.Errorf("got %v, %v and:\n%s", err, readErr, text)
	}
}

func TestReadLocksRefuses(t *testing.T) {
	const good = "provider \"example.com/a/b\" {\n  version = \"1.0.0\"\n  hashes = []\n}\n"
	const module = "module \"github.com/a/b\" \"v1.0.0\" {\n  commit = \"01\"\n  hash = \"h1:x\"\n}\n"
	tests := []struct{ name, text, want string }{
		{"module twice", module + module, "github.com/a/b v1.0.0 is there twice"},
		{"module without a hash", strings.Replace(module, "hash", "#", 1), "Missing required argument"},
		{"syntax", "provider", "block definition required"},
		{"short address", strings.Replace(good, "example.com/", "", 1), "not a whole address"},
		{"path as a version", strings.Replace(good, "1.0.0", "../1.0.0", 1), "is not a version"},
		{"twice", good + good, "is there twice"},
		{"unknown argument", strings.Replace(good, "hashes", "sums = []\nhashes", 1), "Unsupported argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, LockFile), []byte(tt.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadLocks(dir); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
}
