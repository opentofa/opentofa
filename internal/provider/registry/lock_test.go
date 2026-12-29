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

func TestReadLocksRefuses(t *testing.T) {
	const good = "provider \"example.com/a/b\" {\n  version = \"1.0.0\"\n  hashes = []\n}\n"
	tests := []struct{ name, text, want string }{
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
