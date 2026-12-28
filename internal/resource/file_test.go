// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func file(path, content, mode string) *Object {
	return File{}.Object(map[string]string{"path": path, "content": content, "mode": mode})
}

func TestFileLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motd")
	read := func() *Object {
		t.Helper()
		object, err := File{}.Read("/", path)
		if err != nil {
			t.Fatal(err)
		}
		return object
	}

	if got := read(); got != nil {
		t.Fatalf("got %v, want no file", got)
	}
	for _, want := range []*Object{file(path, "hello\n", ""), file(path, "bye\n", "0600"), file(path, "", "0444")} {
		if err := (File{}).Write("/", want); err != nil {
			t.Fatal(err)
		}
		if got := read(); !got.Satisfies(want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("got %v (%v), want no temporary file", entries, err)
	}
	for range 2 {
		if err := (File{}).Delete("/", path); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(); got != nil {
		t.Errorf("got %v, want no file", got)
	}
}

func TestFileReadsSpecialBits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	object, err := File{}.Read("/", path)
	if err != nil {
		t.Fatal(err)
	}
	if got := object.Attributes["mode"]; got != "4755" {
		t.Errorf("mode: got %s, want 4755", got)
	}
}

func TestFileRefusesOtherKinds(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, link} {
		if _, err := (File{}).Read("/", path); err == nil {
			t.Errorf("%s: got no error", path)
		}
	}
}

func TestFileWriteInMissingDirectory(t *testing.T) {
	if err := (File{}).Write("/", file(filepath.Join(t.TempDir(), "missing", "motd"), "", "")); err == nil {
		t.Error("got no error")
	}
}

func TestFileUnderRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := file("/etc/motd", "hello\n", "")
	if err := (File{}).Write(root, want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "motd")); err != nil {
		t.Error(err)
	}
	if got, err := (File{}).Read(root, "/etc/motd"); err != nil || !got.Satisfies(want) {
		t.Errorf("got %v (%v), want %v", got, err, want)
	}
	if err := (File{}).Delete(root, "/etc/motd"); err != nil {
		t.Fatal(err)
	}
	if got, err := (File{}).Read(root, "/etc/motd"); err != nil || got != nil {
		t.Errorf("got %v (%v), want no file", got, err)
	}
}

func TestFileOwner(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "motd"), "")
	mine := strconv.Itoa(os.Getuid())
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "etc", "passwd"), "me:x:"+mine+":1::/:/bin/sh\n")
	want := File{}.Object(map[string]string{"path": "/motd", "content": "a", "owner": "me"})
	if err := (File{}).Write(root, want); err != nil {
		t.Fatal(err)
	}
	if got, err := (File{}).Read(root, "/motd"); err != nil || !got.Satisfies(want) {
		t.Errorf("got %+v (%v), want %+v", got, err, want)
	}
	// An account without a name is a number, as it is read.
	want.Attributes["owner"] = mine
	if err := (File{}).Write(root, want); err != nil {
		t.Error(err)
	}
	want.Attributes["owner"] = "nobody-here"
	if err := (File{}).Write(root, want); err == nil || !strings.Contains(err.Error(), "there is no nobody-here") {
		t.Errorf("got %v, want an unknown owner", err)
	}
}

func TestFileIsValidatedFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "it's here")
	for content, accepted := range map[string]bool{"good\n": true, "bad\n": false} {
		object := File{}.Object(map[string]string{"path": path, "content": content, "validate": "grep -q good %s"})
		if err := (File{}).Write("/", object); (err == nil) != accepted {
			t.Errorf("%q: got %v, want accepted %t", content, err, accepted)
		}
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("got %v (%v), want no temporary file", entries, err)
	}
	if (File{}).Arguments()["validate"].Check("true") == "" {
		t.Error("a command that does not read the file is accepted")
	}
}
