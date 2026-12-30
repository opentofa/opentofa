// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// home makes a system with one user, me, and returns the path of the keys.
func home(t *testing.T) (root, keys string) {
	t.Helper()
	root = t.TempDir()
	for _, dir := range []string{"etc", "home/me"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(root, "etc", "passwd"), "me:x:"+strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid())+"::/home/me:/bin/sh\n")
	return root, filepath.Join(root, "home", "me", authorizedKeys)
}

func TestAuthorizedKey(t *testing.T) {
	root, path := home(t)
	key := func(arguments ...string) *Object {
		values := map[string]string{"user": "me", "key": "ssh-ed25519 AAAA laptop"}
		for i := 0; i < len(arguments); i += 2 {
			values[arguments[i]] = arguments[i+1]
		}
		return AuthorizedKey{}.Object(values)
	}
	const id, other = "me ssh-ed25519 AAAA", "ssh-ed25519 AAAAB other\n"
	for _, step := range []struct {
		object *Object
		text   string
	}{
		{key(), "ssh-ed25519 AAAA laptop\n"},
		{key("options", `from="10.0.0.0/8",no-pty`), `from="10.0.0.0/8",no-pty ssh-ed25519 AAAA laptop` + "\n" + other},
		{key("key", "ssh-ed25519 AAAA"), "ssh-ed25519 AAAA\n" + other},
	} {
		if err := (AuthorizedKey{}).Write(root, step.object); err != nil {
			t.Fatal(err)
		}
		if got, err := (AuthorizedKey{}).Read(root, id); err != nil || !got.Equal(step.object) {
			t.Errorf("got %+v (%v), want %+v", got, err, step.object)
		}
		text, err := os.ReadFile(path)
		if err != nil || string(text) != step.text {
			t.Errorf("got %q (%v), want %q", text, err, step.text)
		}
		if step.text == "ssh-ed25519 AAAA laptop\n" {
			// Someone adds another one, without the end of the line.
			write(t, path, string(text)+other[:len(other)-1])
		}
	}
	for path, mode := range map[string]string{path: "0600", filepath.Dir(path): "0700"} {
		if info, err := os.Stat(path); err != nil || octal(info.Mode()) != mode {
			t.Errorf("%s: got %v (%v), want %s", path, info, err, mode)
		}
	}
	for range 2 {
		if err := (AuthorizedKey{}).Delete(root, id); err != nil {
			t.Fatal(err)
		}
	}
	if text, err := os.ReadFile(path); err != nil || string(text) != other {
		t.Errorf("got %q (%v), want the other key", text, err)
	}
	if got, err := (AuthorizedKey{}).Read(root, "nobody ssh-ed25519 AAAA"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want no key without its user", got, err)
	}
}

func TestAuthorizedKeyStaysInTheHome(t *testing.T) {
	root, _ := home(t)
	if err := os.Mkdir(filepath.Join(root, "secret"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../secret", filepath.Join(root, "home", "me", ".ssh")); err != nil {
		t.Fatal(err)
	}
	object := AuthorizedKey{}.Object(map[string]string{"user": "me", "key": "ssh-ed25519 AAAA"})
	if err := (AuthorizedKey{}).Write(root, object); err == nil {
		t.Error("a link out of the home was followed")
	}
	if left, err := os.ReadDir(filepath.Join(root, "secret")); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want nothing written", left, err)
	}
}

func TestAuthorizedKeyArguments(t *testing.T) {
	check := AuthorizedKey{}.Arguments()["key"].Check
	for key, valid := range map[string]bool{
		"ssh-ed25519 AAAA me@laptop\n": true, "ecdsa-sha2-nistp256 AAAA=": true, "sk-ssh-ed25519@openssh.com AAAA": true,
		"-----BEGIN OPENSSH PRIVATE KEY-----": false, "ssh-ed25519 AAAA\nssh-ed25519 BBBB": false, "AAAA": false,
	} {
		if got := check(key) == ""; got != valid {
			t.Errorf("%q: got valid %t, want %t", key, got, valid)
		}
	}
}
