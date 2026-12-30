// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLinkOfAnotherAccount has a directory that others can change, where a link
// leads to a directory that they cannot: nothing is done through it.
func TestLinkOfAnotherAccount(t *testing.T) {
	root := t.TempDir()
	for _, directory := range []struct {
		name string
		mode os.FileMode
	}{{"etc", 0o700}, {"home", 0o755}, {"home/app", 0o777}, {"home/app/real", 0o755}} {
		if err := os.Mkdir(filepath.Join(root, directory.name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(root, directory.name), directory.mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "kept"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"absolute": filepath.Join(root, "etc"), "relative": "../../etc", "inside": "real"} {
		if err := os.Symlink(target, filepath.Join(root, "home", "app", name)); err != nil {
			t.Fatal(err)
		}
	}
	file := func(path string) *Object {
		return File{}.Object(map[string]string{"path": path, "content": "new\n"})
	}
	for _, link := range []string{"absolute", "relative"} {
		through := "/home/app/" + link
		if got, err := (File{}).Read(root, through+"/kept"); err == nil {
			t.Errorf("%s: got %+v, want no file read through the link", link, got)
		}
		for what, err := range map[string]error{
			"file":             File{}.Write(root, file(through+"/new")),
			"file in place":    File{}.Write(root, file(through+"/kept")),
			"file removed":     File{}.Delete(root, through+"/kept"),
			"directory":        Directory{}.Write(root, Directory{}.Object(map[string]string{"path": through + "/new"})),
			"directory rights": Directory{}.Write(root, Directory{}.Object(map[string]string{"path": through, "mode": "0777"})),
			"link":             Symlink{}.Write(root, declared(map[string]string{"path": through + "/new", "target": "/x"})),
		} {
			if err == nil {
				t.Errorf("%s, %s: got no error, want nothing done through the link", link, what)
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(root, "etc")); err != nil || len(entries) != 1 {
		t.Errorf("got %v (%v), want only the file that was there", entries, err)
	}
	wantContent(t, filepath.Join(root, "etc", "kept"), "secret\n")
	if info, err := os.Stat(filepath.Join(root, "etc")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("got %v (%v), want the rights that it had", info, err)
	}

	// Its rights are not those of a link that leads to it.
	if err := (Directory{}).Write(root, Directory{}.Object(map[string]string{"path": "/home/app/inside", "mode": "0700"})); err == nil {
		t.Error("the rights were changed through a link")
	}
	// A link that stays in the directory is the business of its owner.
	if err := (File{}).Write(root, file("/home/app/inside/new")); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(root, "home", "app", "real", "new"), "new\n")

	// Above, the links are those of root: they are followed, inside the root.
	if err := os.Symlink("/home/app/real", filepath.Join(root, "srv")); err != nil {
		t.Fatal(err)
	}
	if err := (File{}).Write(root, file("/srv/other")); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(root, "home", "app", "real", "other"), "new\n")
	if got, err := (File{}).Read(root, "/srv/other"); err != nil || got == nil || string(got.Content) != "new\n" {
		t.Errorf("got %+v (%v), want the file", got, err)
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s: got %q (%v), want %q", path, got, err, want)
	}
}
