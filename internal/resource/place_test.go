// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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

// shared makes a directory that others can change, and one with a secret that they
// cannot.
func shared(t *testing.T) (open, closed string) {
	t.Helper()
	root := t.TempDir()
	open, closed = filepath.Join(root, "open"), filepath.Join(root, "closed")
	for _, directory := range []string{open, closed} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	return open, closed
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// wantOnly checks what a directory holds.
func wantOnly(t *testing.T, directory string, names ...string) {
	t.Helper()
	var got []string
	entries, err := os.ReadDir(directory)
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if err != nil || strings.Join(got, " ") != strings.Join(names, " ") {
		t.Errorf("%s: got %q (%v), want %q", directory, got, err, names)
	}
}

func TestArchiveInTheDirectoryOfAnotherAccount(t *testing.T) {
	data := tarOf(t, false, entry{name: "a", kind: tar.TypeReg, mode: 0o644, content: "a"})
	for name, attack := range map[string]func(open, closed string) string{
		"parent is a link": func(open, closed string) string {
			link(t, closed, filepath.Join(open, "up"))
			return filepath.Join(open, "up", "app")
		},
		"directory is a link": func(open, closed string) string {
			link(t, filepath.Join(closed, "app"), filepath.Join(open, "app"))
			return filepath.Join(open, "app")
		},
	} {
		t.Run(name, func(t *testing.T) {
			open, closed := shared(t)
			object := saved(t, closed, "a.tar", data, "0")
			if err := (Archive{}).Write("/", object); err != nil {
				t.Fatal(err)
			}
			path := attack(open, closed)
			if got, err := (Archive{}).Read("/", path); err == nil {
				t.Errorf("got %+v, want nothing read through the link", got)
			}
			object.Attributes["path"] = path
			if err := (Archive{}).Write("/", object); err == nil {
				t.Error("the archive was extracted through the link")
			}
			if err := (Archive{}).Delete("/", path); err == nil {
				t.Error("the directory was removed through the link")
			}
			wantOnly(t, closed, "a.tar", "app")
			wantOnly(t, filepath.Join(closed, "app"), archiveMark, "a")
			for _, entry := range []string{"up", "app"} {
				if info, err := os.Lstat(filepath.Join(open, entry)); err == nil && info.Mode()&fs.ModeSymlink == 0 {
					t.Errorf("got %v, want the link to stay", info)
				}
			}
			if left, err := filepath.Glob(filepath.Join(open, ".tofa-*")); err != nil || len(left) > 0 {
				t.Errorf("got %v (%v), want no temporary directory", left, err)
			}
		})
	}
}

// TestArchiveKeepsWhatIsNotItsOwn has another directory in place of the extracted one,
// which its owner put there after the plan.
func TestArchiveKeepsWhatIsNotItsOwn(t *testing.T) {
	open, closed := shared(t)
	object := saved(t, closed, "a.tar", tarOf(t, false, entry{name: "a", kind: tar.TypeReg, mode: 0o644}), "0")
	path := filepath.Join(open, "app")
	object.Attributes["path"] = path
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(path, "kept"), "")
	for what, err := range map[string]error{"written": Archive{}.Write("/", object), "removed": Archive{}.Delete("/", path)} {
		if err == nil || !strings.Contains(err.Error(), "does not come from an archive") {
			t.Errorf("%s: got %v, want the directory to be refused", what, err)
		}
	}
	wantOnly(t, path, "kept")
	wantOnly(t, open, "app")
}

// TestArchiveByALinkInside has a link to another archive of the same directory.
func TestArchiveByALinkInside(t *testing.T) {
	open, closed := shared(t)
	object := saved(t, closed, "a.tar", tarOf(t, false, entry{name: "a", kind: tar.TypeReg, mode: 0o644}), "0")
	object.Attributes["path"] = filepath.Join(open, "real")
	if err := (Archive{}).Write("/", object); err != nil {
		t.Fatal(err)
	}
	link(t, "real", filepath.Join(open, "app"))
	if err := (Archive{}).Delete("/", filepath.Join(open, "app")); err == nil {
		t.Error("got no error")
	}
	wantOnly(t, filepath.Join(open, "real"), archiveMark, "a")
}

func TestReplacedDirectory(t *testing.T) {
	_, closed := shared(t)
	directory, err := os.OpenRoot(closed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	write(t, filepath.Join(closed, "kept"), "")
	if err := emptyAndOurs(directory); !errors.Is(err, errReplaced) {
		t.Errorf("got %v, want a directory with something in it to be refused", err)
	}
	made, err := makeEmpty(directory, "new")
	if err != nil {
		t.Fatal(err)
	}
	if err := made.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSourceOfAnotherAccount(t *testing.T) {
	open, closed := shared(t)
	object := saved(t, closed, "a.tar", tarOf(t, false, entry{name: "a", kind: tar.TypeReg, mode: 0o644}), "0")
	link(t, filepath.Join(closed, "a.tar"), filepath.Join(open, "a.tar"))
	if err := syscall.Mkfifo(filepath.Join(open, "pipe.tar"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"a.tar": "escapes", "pipe.tar": "not a regular file"} {
		object.Options["source"] = filepath.Join(open, name)
		if err := (Archive{}).Write("/", object); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
	// This link is the one of root.
	link(t, "/open/real.tar", filepath.Join(closed, "current.tar"))
	write(t, filepath.Join(open, "real.tar"), contentOf(t, filepath.Join(closed, "a.tar")))
	object.Attributes["path"], object.Options["source"] = "/closed/app", "/closed/current.tar"
	if err := (Archive{}).Write(filepath.Dir(open), object); err != nil {
		t.Error(err)
	}

	// What was checked is what is extracted, whatever becomes of the source.
	source := filepath.Join(open, "b.tar")
	write(t, source, "checked")
	work, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = work.Close() }()
	file, err := checkedCopy("/", source, sumText(t, "checked"), work)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	write(t, source, "another")
	if got, err := io.ReadAll(file); err != nil || string(got) != "checked" {
		t.Errorf("got %q (%v), want what was checked", got, err)
	}
}

// TestDownloadInTheDirectoryOfAnotherAccount has the owner of the directory put a link
// in place of the file while the program writes it.
func TestDownloadInTheDirectoryOfAnotherAccount(t *testing.T) {
	const swap = `for draft in "$OPEN"/.tofa-*; do rm "$draft"; ln -s "$CLOSED/kept" "$draft"; done
`
	programs := map[string]struct{ url, script string }{
		"curl": {"https://example.com/tool", swap + `while [ "$1" != --output ]; do shift; done
echo altered >"$2"
`},
		"registry": {"oci://example.com/tool", swap + `echo altered >"$(sed -n 's/^output = "\(.*\)"/\1/p')"
printf 'HTTP/1.1 200 OK\n\ntofa-answer 200 \n'
`},
		"wget": {"https://example.com/tool", swap + `for one; do case $one in --output-document=*) echo altered >"${one#*=}" ;; esac; done
`},
	}
	for name, program := range programs {
		t.Run(name, func(t *testing.T) {
			open, closed := shared(t)
			t.Setenv("OPEN", open)
			t.Setenv("CLOSED", closed)
			write(t, filepath.Join(closed, "kept"), "secret")
			command := "curl"
			if name == "wget" {
				command = name
			}
			fakeCommands(t, map[string]string{command: program.script})
			if name == "wget" {
				onlyCommands(t, "wget", "rm", "ln", "sh")
			}
			_ = Download{}.Write("/", Download{}.Object(map[string]string{"path": filepath.Join(open, "tool"), "url": program.url, "sha256": sumText(t, "altered\n")}))
			wantContent(t, filepath.Join(closed, "kept"), "secret")
		})
	}
	open, closed := shared(t)
	write(t, filepath.Join(closed, "kept"), "secret")
	link(t, closed, filepath.Join(open, "up"))
	if got, err := (Download{}).Read("/", filepath.Join(open, "up", "kept")); err == nil {
		t.Errorf("got %+v, want nothing read through the link", got)
	}
}

// onlyCommands leaves no other command than these.
func onlyCommands(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		for _, from := range filepath.SplitList(os.Getenv("PATH")) {
			if _, err := os.Stat(filepath.Join(from, name)); err == nil {
				link(t, filepath.Join(from, name), filepath.Join(dir, name))
				break
			}
		}
	}
	t.Setenv("PATH", dir)
}

func TestKeyOfAHomeInTheDirectoryOfAnotherAccount(t *testing.T) {
	root, _ := home(t)
	object := AuthorizedKey{}.Object(map[string]string{"user": "me", "key": "ssh-ed25519 AAAA"})
	if err := os.Mkdir(filepath.Join(root, "secret"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "home", "me")); err != nil {
		t.Fatal(err)
	}
	link(t, "../secret", filepath.Join(root, "home", "me"))
	// This link is the one of root.
	if err := (AuthorizedKey{}).Write(root, object); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "secret", ".ssh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "home"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := (AuthorizedKey{}).Write(root, object); err == nil {
		t.Error("the link of another account was followed")
	}
	wantOnly(t, filepath.Join(root, "secret"))
}

// TestKeysOfAnotherAccount has the keys of a user lead to a file that the user cannot
// read, which would become one of the user.
func TestKeysOfAnotherAccount(t *testing.T) {
	root, keys := home(t)
	write(t, filepath.Join(root, "etc", "passwd"), "me:x:"+strconv.Itoa(os.Getuid()+1)+":"+strconv.Itoa(os.Getgid()+1)+"::/home/me:/bin/sh\n")
	if err := os.Mkdir(filepath.Dir(keys), 0o700); err != nil {
		t.Fatal(err)
	}
	object := AuthorizedKey{}.Object(map[string]string{"user": "me", "key": "ssh-ed25519 AAAA"})
	secret := filepath.Join(root, "home", "me", "secret")
	write(t, secret, "secret\n")
	for name, put := range map[string]func() error{
		"link":        func() error { return os.Symlink("../secret", keys) },
		"second name": func() error { return os.Link(secret, keys) },
		"open link":   func() error { return errors.Join(os.Chmod(secret, 0o644), os.Symlink("../secret", keys)) },
	} {
		if err := errors.Join(os.Chmod(secret, 0o600), put()); err != nil {
			t.Fatal(err)
		}
		if err := (AuthorizedKey{}).Write(root, object); err == nil || !strings.Contains(err.Error(), "of another account") {
			t.Errorf("%s: got %v, want the file to be refused", name, err)
		}
		if err := os.Remove(keys); err != nil {
			t.Fatal(err)
		}
	}
	// Its directory can also be a link, to one where the user does not enter.
	closed := filepath.Join(root, "home", "me", "closed")
	if err := errors.Join(os.Mkdir(closed, 0o700), os.Remove(filepath.Dir(keys)), os.Symlink("closed", filepath.Dir(keys))); err != nil {
		t.Fatal(err)
	}
	write(t, keys, "secret\n")
	if err := os.Chmod(keys, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (AuthorizedKey{}).Write(root, object); err == nil || !strings.Contains(err.Error(), "of another account") {
		t.Errorf("got %v, want the file to be refused", err)
	}
	if err := errors.Join(os.Remove(filepath.Dir(keys)), os.Mkdir(filepath.Dir(keys), 0o700)); err != nil {
		t.Fatal(err)
	}
	// The user can read this one, that root wrote.
	write(t, keys, "ssh-ed25519 BBBB\n")
	if err := os.Chmod(keys, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (AuthorizedKey{}).Write(root, object); err != nil {
		t.Error(err)
	}
	wantContent(t, keys, "ssh-ed25519 BBBB\nssh-ed25519 AAAA\n")
}

func TestMountInTheDirectoryOfAnotherAccount(t *testing.T) {
	table, info := fstab, mountInfo
	t.Cleanup(func() { fstab, mountInfo = table, info })
	work := t.TempDir()
	fstab, mountInfo = filepath.Join(work, "fstab"), filepath.Join(work, "mountinfo")
	write(t, fstab, "")
	write(t, mountInfo, "")
	t.Setenv("INFO", mountInfo)
	// Like the kernel, it tells where the links lead.
	dir := fakeCommands(t, map[string]string{
		"mount": `[ -z "$SWAP" ] || { rmdir "$2"; ln -s "$SWAP" "$2"; }
echo "1 1 0:1 / $(readlink -f "$2") rw" >"$INFO"; echo mount >>"$FAKE/log"
`,
		"umount":    `: >"$INFO"; echo umount >>"$FAKE/log"` + "\n",
		"systemctl": "\n",
	})
	open, closed := shared(t)
	link(t, closed, filepath.Join(open, "link"))
	if err := os.Mkdir(filepath.Join(open, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	disk := func(name string) *Object {
		return Mount{}.Object(map[string]string{"path": filepath.Join(open, name), "source": "/dev/vdb", "type": "ext4"})
	}
	if err := (Mount{}).Write("/", disk("link")); err == nil || !strings.Contains(err.Error(), "someone else than root") {
		t.Errorf("got %v, want the link to be refused", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "log")); err == nil {
		t.Error("something was mounted")
	}
	if err := (Mount{}).Write("/", disk("data")); err != nil {
		t.Error(err)
	}
	// The link comes at the last moment.
	write(t, mountInfo, "")
	t.Setenv("SWAP", closed)
	if err := (Mount{}).Write("/", disk("data")); err == nil || !strings.Contains(err.Error(), "somewhere else") {
		t.Errorf("got %v, want it to be told", err)
	}
	wantContent(t, filepath.Join(dir, "log"), "mount\nmount\numount\n")
	wantContent(t, mountInfo, "")
}

func TestCopiesInTheDirectoryOfAnotherAccount(t *testing.T) {
	open, closed := shared(t)
	write(t, filepath.Join(closed, "a.rpmsave"), "")
	link(t, closed, filepath.Join(open, "up"))
	if err := deleteNew("/", map[string]fs.FileInfo{filepath.Join(open, "up", "a.rpmsave"): nil}); err == nil {
		t.Error("got no error")
	}
	wantOnly(t, closed, "a.rpmsave")
}

func TestSurveyInTheDirectoryOfAnotherAccount(t *testing.T) {
	open, closed := shared(t)
	write(t, filepath.Join(closed, "a.conf"), "secret")
	link(t, closed, filepath.Join(open, "conf.d"))
	if text, err := readRegular("/", filepath.Join(open, "conf.d", "a.conf")); err == nil {
		t.Errorf("got %q, want nothing read through the link", text)
	}
	link(t, ".", filepath.Join(open, "again"))
	for _, name := range []string{"conf.d", "again"} {
		if entries, err := (&surveyor{root: "/"}).entries(filepath.Join(open, name)); err == nil {
			t.Errorf("%s: got %v, want nothing listed through the link", name, entries)
		}
	}
	if got := statusOf("/", filepath.Join(open, "conf.d", "a.conf"), strings.Repeat("0", 64)); got != unreadable {
		t.Errorf("got %v, want a file that cannot be read", got)
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s: got %q (%v), want %q", path, got, err, want)
	}
}

func contentOf(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}
