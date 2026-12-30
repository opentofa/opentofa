// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSealed(t *testing.T) {
	dir := t.TempDir()
	path, key := filepath.Join(dir, "file"), filepath.Join(dir, "key.txt")
	for _, want := range []bool{true, false} {
		if created, err := WriteSealed(path, key, []byte("hunter2")); err != nil || created != want {
			t.Fatalf("got %v and %v, want %v", created, err, want)
		}
	}
	sealed, err := os.ReadFile(path)
	if err != nil || bytes.Contains(sealed, []byte("hunter2")) {
		t.Errorf("got %q and %v, want an encrypted file", sealed, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v and %v, want the mode 0600", info.Mode(), err)
	}
	if text, sealed, err := ReadSealed(path, key); err != nil || !sealed || string(text) != "hunter2" {
		t.Errorf("got %q and %v", text, err)
	}
	if _, _, err := ReadSealed(path, filepath.Join(dir, "other.txt")); !errors.Is(err, ErrNoKey) {
		t.Errorf("got %v, want %v", err, ErrNoKey)
	}
}
