// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

// save applies a secret content to a store and returns its digest.
func save(t *testing.T, store *Store) (digest string) {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	unlock := lock(t, store)
	defer func() { _ = unlock() }()
	if digest, err = store.PutContent([]byte("hunter2")); err != nil {
		t.Fatal(err)
	}
	state.Resources["file.secret"] = &Resource{Type: "file", Versions: []Version{{SHA256: digest}}}
	if err := store.Write(state); err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestNothingIsInClear(t *testing.T) {
	dir := t.TempDir()
	store := newStore(dir)
	digest := save(t, store)
	if !store.KeyCreated {
		t.Error("the creation of the key is not told")
	}
	err := filepath.WalkDir(store.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		for _, secret := range []string{"hunter2", "file.secret", digest} {
			if bytes.Contains(text, []byte(secret)) || strings.Contains(path, digest) {
				t.Errorf("%s tells %q", path, secret)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	again := newStore(dir)
	if state, err := again.Read(); err != nil || state.Resources["file.secret"] == nil {
		t.Fatalf("got %v (%v), want the saved state", state, err)
	}
	if content, err := again.Content(digest); err != nil || string(content) != "hunter2" {
		t.Errorf("got %q (%v)", content, err)
	}
	if again.KeyCreated {
		t.Error("the key was created twice")
	}
}

func TestKeyProblems(t *testing.T) {
	tests := []struct {
		name   string
		change func(key string) error
		want   string
	}{
		{"missing", os.Remove, "its key is missing"},
		{"readable by others", func(key string) error { return os.Chmod(key, 0o644) }, "chmod 600"},
		{"not a key", func(key string) error { return os.WriteFile(key, []byte("secret"), 0o600) }, "key.txt: "},
		{"another key", func(key string) error { return errors.Join(os.Remove(key), createKey(key)) }, "state.age was encrypted with another key than those of "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			save(t, newStore(dir))
			if err := tt.change(filepath.Join(dir, "key.txt")); err != nil {
				t.Fatal(err)
			}
			if _, err := newStore(dir).Read(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSeveralKeys(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key.txt")
	first, errFirst := age.GenerateHybridIdentity()
	second, errSecond := age.GenerateHybridIdentity()
	if err := errors.Join(errFirst, errSecond, os.WriteFile(key, []byte(first.String()+"\n"+second.String()+"\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	save(t, newStore(dir))
	// Either one is enough.
	if err := os.WriteFile(key, []byte(second.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newStore(dir).Read(); err != nil {
		t.Error(err)
	}
}

func TestClearStateIsEncrypted(t *testing.T) {
	dir := t.TempDir()
	store := newStore(dir)
	sum := sha256.Sum256([]byte("old"))
	digest := hex.EncodeToString(sum[:])
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, errWrite := writer.Write([]byte("old"))
	text, errJSON := json.Marshal(State{Format: format, Resources: map[string]*Resource{"file.a": {Versions: []Version{{SHA256: digest}}}}})
	contents := filepath.Join(store.dir, contentsName)
	if err := errors.Join(errWrite, writer.Close(), errJSON, os.MkdirAll(contents, 0o700),
		os.WriteFile(filepath.Join(contents, digest), compressed.Bytes(), 0o600),
		os.WriteFile(filepath.Join(store.dir, clearName), text, 0o600)); err != nil {
		t.Fatal(err)
	}

	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	unlock := lock(t, store)
	if err := errors.Join(store.Prune(state), unlock()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(contents, digest), filepath.Join(store.dir, clearName)} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: got %v, want no file in clear", path, err)
		}
	}
	again := newStore(dir)
	if _, err := again.Read(); err != nil {
		t.Fatal(err)
	}
	if content, err := again.Content(digest); err != nil || string(content) != "old" {
		t.Errorf("got %q (%v)", content, err)
	}
}
