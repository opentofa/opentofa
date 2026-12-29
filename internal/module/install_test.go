// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/module/moduletest"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// world is a server with a repository, and a configuration that trusts a key.
type world struct {
	*testing.T
	server     *moduletest.Server
	repository *moduletest.Repository
	key        *moduletest.SSH
	trusted    []Trust
	dir        string
	// change changes the installer.
	change func(*Installer)
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{T: t, server: moduletest.NewServer(t), key: moduletest.NewSSH(t), dir: t.TempDir()}
	w.repository = w.server.Repository("org/modules")
	w.trusted = []Trust{trust(t, "github.com/org", w.key.Public())}
	t.Setenv(registry.CacheVariable, t.TempDir())
	return w
}

func files(text string) map[string]string {
	return map[string]string{"nginx/main.hcl": text, "README.md": "read me", "shared/text": "shared"}
}

// publish adds a signed version, whose module holds the name.
func (w *world) publish(tag string) string {
	w.Helper()
	id := w.repository.Commit(files(tag), nil)
	w.repository.Tag(tag, id, w.key)
	return id
}

// source reads "ADDRESS CONSTRAINT".
func (w *world) source(text string) *Source {
	w.Helper()
	address, version, _ := strings.Cut(text, " ")
	source, err := ParseSource(address, version)
	if err != nil {
		w.Fatal(err)
	}
	return source
}

// install installs modules as tofa init does, and returns what it said.
func (w *world) install(sources ...string) (string, error) {
	w.Helper()
	var said strings.Builder
	err := registry.Update(w.Context(), w.dir, func(locked *registry.Locked) error {
		installer := NewInstaller(w.Context(), locked.Modules, func(text string) { said.WriteString(text + "\n") })
		if w.change != nil {
			w.change(installer)
		}
		for _, text := range sources {
			if _, err := installer.Open(w.source(text), w.trusted); err != nil {
				return err
			}
		}
		locked.Modules = installer.Locks()
		return nil
	})
	return said.String(), err
}

func (w *world) mustInstall(sources ...string) string {
	w.Helper()
	said, err := w.install(sources...)
	if err != nil {
		w.Fatal(err)
	}
	return said
}

// content returns what a file of an installed module holds.
func (w *world) content(source, path string) (string, error) {
	w.Helper()
	tree, err := NewInstalled(w.dir).Open(w.source(source), w.trusted)
	if err != nil {
		return "", err
	}
	content, err := tree.Read(path)
	return string(content), err
}

func (w *world) wantContent(source, want string) {
	w.Helper()
	if got, err := w.content(source, "nginx/main.hcl"); err != nil || got != want {
		w.Errorf("%s: got %q and %v, want %q", source, got, err, want)
	}
}

func (w *world) wantError(err error, want string) {
	w.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		w.Errorf("got %v, want an error with %q", err, want)
	}
}

func (w *world) locks() []*registry.ModuleLock {
	w.Helper()
	locked, err := registry.ReadLocked(w.dir)
	if err != nil {
		w.Fatal(err)
	}
	return locked.Modules
}

// cached returns the files of the cache.
func (w *world) cached() []string {
	w.Helper()
	var found []string
	err := filepath.WalkDir(os.Getenv(registry.CacheVariable), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		w.Fatal(err)
	}
	return found
}

const nginx = "github.com/org/modules//nginx"

func TestInstall(t *testing.T) {
	w := newWorld(t)
	id := w.publish("v1.2.0")
	w.publish("v1.3.0-rc1")
	w.publish("2.0.0")
	w.publish("not-a-version")
	_, err := w.content(nginx+" ~> 1.2", "nginx/main.hcl")
	w.wantError(err, "it is not installed: run tofa init")

	said := w.mustInstall(nginx+" ~> 1.2", "github.com/org/modules ~> 1.2")
	want := "github.com/org/modules v1.2.0: downloading\ngithub.com/org/modules v1.2.0: installed, the tag v1.2.0 signed by " + w.key.Fingerprint() + "\n"
	if said != want {
		t.Errorf("got %q, want %q", said, want)
	}
	w.wantContent(nginx+" ~> 1.2", "v1.2.0")
	locks := w.locks()
	if len(locks) != 1 || locks[0].Ref != "v1.2.0" || locks[0].Commit != id || locks[0].SignedBy != w.key.Fingerprint() || locks[0].Unsigned || !strings.HasPrefix(locks[0].Hash, "h1:") || !slices.Equal(locks[0].Constraints, []string{"~> 1.2"}) {
		t.Errorf("got %+v", locks)
	}

	// A newer version does not change what is locked, and nothing is asked.
	w.publish("v1.2.1")
	w.server.Asked()
	if said := w.mustInstall(nginx + " ~> 1.2"); said != "github.com/org/modules v1.2.0: already installed\n" {
		t.Errorf("got %q", said)
	}
	// Neither does a new constraint that it fits.
	w.mustInstall(nginx+" ~> 1.2", nginx+" >= 1.0")
	if asked := w.server.Asked(); len(asked) > 0 {
		t.Errorf("got %v, want no request", asked)
	}
	w.wantContent(nginx+" >= 1.0", "v1.2.0")

	// Another one has its own version, next to the other.
	w.mustInstall(nginx+" ~> 1.2", nginx+" >= 2.0")
	w.wantContent(nginx+" ~> 1.2", "v1.2.0")
	w.wantContent(nginx+" >= 2.0", "2.0.0")
	_, err = w.content(nginx+" >= 1.0", "nginx/main.hcl")
	w.wantError(err, "run tofa init")

	signed := w.repository.Commit(files("commit"), w.key)
	w.change = func(i *Installer) { i.Upgrade = true }
	w.mustInstall(nginx+" ~> 1.2", nginx+" >= 1.0", nginx+" 1.3.0-rc1", nginx+"?ref=not-a-version", nginx+"?ref="+signed)
	w.wantContent(nginx+" ~> 1.2", "v1.2.1")
	w.wantContent(nginx+" >= 1.0", "2.0.0")
	w.wantContent(nginx+" 1.3.0-rc1", "v1.3.0-rc1")
	w.wantContent(nginx+"?ref=not-a-version", "not-a-version")
	w.wantContent(nginx+"?ref="+signed, "commit")
}

// TestOverSSH reaches the same repository with a program in place of ssh: the
// configuration of the user counts.
func TestOverSSH(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	program := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$@\" >"+program+".log\nexec git upload-pack "+w.repository.Dir+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", program)
	const source = "ssh://git@github.com/org/modules.git//nginx 1.0.0"
	w.mustInstall(source)
	w.wantContent(source, "v1.0.0")
	// The version is the same one over https.
	w.wantContent(nginx+" 1.0.0", "v1.0.0")
	if log, err := os.ReadFile(program + ".log"); err != nil || !strings.Contains(string(log), "git@github.com git-upload-pack '/org/modules.git'") {
		t.Errorf("got %q and %v", log, err)
	}
}

func TestInstallRefuses(t *testing.T) {
	other := moduletest.NewSSH(t)
	tests := []struct {
		name   string
		change func(*world)
		source string
		want   string
	}{
		{"no tag", func(*world) {}, nginx + " 1.0.0", "no version fits 1.0.0: it has no tag such as v1.2.3"},
		{"no version that fits", func(w *world) { w.publish("v0.9.0") }, nginx + " ~> 1.0", "no version fits ~> 1.0: the newest version is 0.9.0"},
		{"unknown repository", func(*world) {}, "github.com/org/other 1.0.0", "cannot read https://github.com/org/other\ngit: "},
		{"unknown tag", func(*world) {}, nginx + "?ref=v1.0.0", "the repository has no such tag"},
		{"unknown commit", func(*world) {}, nginx + "?ref=" + strings.Repeat("a", 40), "cannot read"},
		{"branch", func(w *world) { w.repository.Ref("refs/heads/main", w.repository.Commit(files("x"), w.key)) }, nginx + "?ref=main", "this is a branch, whose files change: name a tag, or the commit that it has now, "},
		{"nothing signed", func(w *world) { w.repository.Ref("refs/tags/v1.0.0", w.repository.Commit(files("x"), nil)) }, nginx + " 1.0.0", "tofa init -allow-unsigned=github.com/org/modules"},
		{"another key", func(w *world) { w.repository.Tag("v1.0.0", w.repository.Commit(files("x"), nil), other) }, nginx + " 1.0.0", other.Fingerprint()},
		{"key of another organisation", func(w *world) {
			w.trusted = append(w.trusted, trust(w.T, "github.com/another", other.Public()))
			w.repository.Tag("v1.0.0", w.repository.Commit(files("x"), nil), other)
		}, nginx + " 1.0.0", "It is not one of the keys that are trusted for github.com/org,"},
		{"renamed tag", func(w *world) {
			w.publish("v1.0.0")
			w.repository.Ref("refs/tags/v1.1.0", "refs/tags/v1.0.0")
		}, nginx + " 1.1.0", `the tag v1.1.0 holds the tag "v1.0.0": it was renamed`},
		{"tag of a tag", func(w *world) {
			w.repository.Ref("refs/tags/v1.0.0", w.repository.Object("tag", "object "+strings.Repeat("a", 40)+"\ntype tag\ntag v1.0.0\n\nx"))
		}, nginx + " 1.0.0", "cannot read"},
		{"tag of a tree", func(w *world) { w.repository.Ref("refs/tags/v1.0.0", w.repository.Tree(files("x"))) }, nginx + " 1.0.0", "it names a tree, not a commit"},
		{"two tags for a version", func(w *world) {
			w.publish("v1.0.0")
			w.repository.Tag("1.0.0", w.repository.Commit(files("x"), nil), w.key)
		}, nginx + " 1.0.0", "the tags 1.0.0 and v1.0.0 are for the same version"},
		{"too many refs", func(w *world) {
			w.publish("v1.0.0")
			w.change = func(i *Installer) { i.limit.refs = 10 }
		}, nginx + " 1.0.0", "too many tags and branches"},
		{"too large to download", func(w *world) {
			w.publish("v1.0.0")
			w.change = func(i *Installer) { i.limit.download = 10 }
		}, nginx + " 1.0.0", "the repository is larger than"},
		{"too large", func(w *world) {
			w.publish("v1.0.0")
			w.change = func(i *Installer) { i.limit.size = 600 }
			w.repository.Tag("v1.0.0", w.repository.Commit(map[string]string{"a": strings.Repeat("a", 601)}, nil), w.key)
		}, nginx + " 1.0.0", "the files of the repository are too large"},
		{"too many files", func(w *world) {
			w.publish("v1.0.0")
			w.change = func(i *Installer) { i.limit.files = 3 }
		}, nginx + " 1.0.0", "the repository has too many files"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			tt.change(w)
			_, err := w.install(tt.source)
			w.wantError(err, tt.want)
			if cached := w.cached(); len(cached) > 0 {
				t.Errorf("got %v, want nothing in the cache", cached)
			}
			if locks := w.locks(); len(locks) > 0 {
				t.Errorf("got %+v, want nothing locked", locks)
			}
		})
	}
}

func TestUnsigned(t *testing.T) {
	w := newWorld(t)
	w.repository.Ref("refs/tags/v1.0.0", w.repository.Commit(files("one"), nil))
	const source = nginx + " ~> 1.0"
	accept := func(i *Installer) { i.Unsigned = []string{repository} }
	w.change = accept
	if said := w.mustInstall(source); !strings.Contains(said, "NOT VERIFIED: nothing proves who made it") {
		t.Errorf("got %q", said)
	}
	if locks := w.locks(); !locks[0].Unsigned || locks[0].SignedBy != "" {
		t.Errorf("got %+v, want it to tell that nothing is proved", locks[0])
	}
	w.wantContent(source, "one")

	// The lock file is enough on another computer, for this version only.
	w.change = nil
	t.Setenv(registry.CacheVariable, t.TempDir())
	w.mustInstall(source)
	w.wantContent(source, "one")
	w.repository.Ref("refs/tags/v1.1.0", w.repository.Commit(files("two"), nil))
	w.change = func(i *Installer) { i.Upgrade = true }
	_, err := w.install(source)
	w.wantError(err, "-allow-unsigned")

	// Nobody accepts a signature that is wrong.
	w.repository.Tag("v1.2.0", w.repository.Commit(files("three"), nil), moduletest.NewSSH(t))
	w.change = func(i *Installer) { i.Upgrade = true; accept(i) }
	_, err = w.install(source)
	w.wantError(err, "It is not one of the keys that are trusted")

	// Without any key, a signature proves nothing.
	w.trusted, w.change = nil, nil
	_, err = w.install(nginx + " 1.2.0")
	w.wantError(err, "no key is trusted for github.com/org/modules")
	w.change = accept
	w.mustInstall(nginx + " 1.2.0")
	w.wantContent(nginx+" 1.2.0", "three")
}

// TestMovedTag gives a locked version to another commit, signed by the same key.
func TestMovedTag(t *testing.T) {
	w := newWorld(t)
	former := w.publish("v1.0.0")
	const source = nginx + " ~> 1.0"
	w.mustInstall(source)
	now := w.repository.Commit(files("changed"), nil)
	w.repository.Tag("v1.0.0", now, w.key)
	// What is installed goes on.
	w.mustInstall(source)
	w.wantContent(source, "v1.0.0")

	for _, upgrade := range []bool{true, false, true} {
		if !upgrade {
			t.Setenv(registry.CacheVariable, t.TempDir())
		}
		w.change = func(i *Installer) { i.Upgrade = upgrade; i.Unsigned = []string{repository} }
		_, err := w.install(source)
		w.wantError(err, "the tag was moved. It is now the commit\n  "+now+"\nand .tofa.lock.hcl has\n  "+former+"\n")
	}
	if locks := w.locks(); len(locks) != 1 || locks[0].Commit != former {
		t.Errorf("got %+v, want the former lock", locks)
	}
}

func TestChangedFiles(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	const source = nginx + " 1.0.0"
	w.mustInstall(source)
	installed := filepath.Join(os.Getenv(registry.CacheVariable), "modules", repository+"@", "v1.0.0", w.locks()[0].Commit)
	for name, change := range map[string]func() error{
		"another content": func() error {
			return os.WriteFile(filepath.Join(installed, "files", "nginx", "main.hcl"), []byte("altered"), 0o600)
		},
		"another file": func() error {
			return os.WriteFile(filepath.Join(installed, "files", "nginx", "other.hcl"), []byte("x"), 0o600)
		},
		"a file that nobody reads": func() error { return os.Remove(filepath.Join(installed, "files", "README.md")) },
		"another commit":           func() error { return os.WriteFile(filepath.Join(installed, "commit"), []byte("x"), 0o600) },
		"another tag":              func() error { return os.WriteFile(filepath.Join(installed, "tag"), []byte("x"), 0o600) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		_, err := w.content(source, "nginx/main.hcl")
		w.wantError(err, "they were changed. Run tofa init, which gets them again")
		w.mustInstall(source)
		w.wantContent(source, "v1.0.0")
		if t.Failed() {
			t.Fatal(name)
		}
	}

	// The lock file tells another hash: what the server gives is refused too.
	err := registry.Update(t.Context(), w.dir, func(locked *registry.Locked) error {
		locked.Modules[0].Hash = "h1:x"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.install(source)
	w.wantError(err, "the files of the commit are not those of .tofa.lock.hcl")
}

// TestTrustChanges removes a key from the configuration once a module is there,
// then signs the same version with another one.
func TestTrustChanges(t *testing.T) {
	w := newWorld(t)
	id := w.publish("v1.0.0")
	const source = nginx + " ~> 1.0"
	w.mustInstall(source)
	other := moduletest.NewPGP(t)
	w.trusted = []Trust{trust(t, repository, other.Public())}
	_, err := w.content(source, "nginx/main.hcl")
	w.wantError(err, "It is not one of the keys that are trusted")
	_, err = w.install(source)
	w.wantError(err, "It is not one of the keys that are trusted")

	w.repository.Tag("v1.0.0", id, other)
	if said := w.mustInstall(source); !strings.Contains(said, "warning, v1.0.0 was signed by another key, "+w.key.Fingerprint()) {
		t.Errorf("got %q", said)
	}
	w.wantContent(source, "v1.0.0")

	w.repository.Tag("v1.1.0", id, w.key)
	w.trusted = append(w.trusted, trust(t, repository, w.key.Public()))
	w.change = func(i *Installer) { i.Upgrade = true }
	if said := w.mustInstall(source); !strings.Contains(said, "v1.1.0: warning, v1.0.0 was signed by another key, "+other.Fingerprint()) {
		t.Errorf("got %q", said)
	}

	// Without any network, the reason is still the key.
	w.trusted, w.change = nil, nil
	w.server.Handle("/org/modules/info/refs", http.NotFound)
	_, err = w.install(source)
	w.wantError(err, "no key is trusted for github.com/org/modules")
}

func TestTreeOfLinks(t *testing.T) {
	tree := map[string]string{
		"main.hcl": "main", "dir/a": "-> ../main.hcl", "dir/b": "-> a", "copy": "-> dir", "deep/x/y": "-> ../../copy/b", "same": "-> ./dir/../dir//b",
	}
	w := newWorld(t)
	w.repository.Tag("v1.0.0", w.repository.Commit(tree, nil), w.key)
	w.mustInstall("github.com/org/modules 1.0.0")
	for path := range tree {
		if path == "copy" {
			path = "copy/a"
		}
		if got, err := w.content("github.com/org/modules 1.0.0", path); err != nil || got != "main" {
			t.Errorf("%s: got %q and %v", path, got, err)
		}
	}
	for _, path := range w.cached() {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: got %v and %v, want a file that only its user reads", path, info, err)
		}
	}

	for _, tt := range []struct{ name, path, link, want string }{
		{"absolute", "a", "/etc/passwd", "the link a: it leaves the repository"},
		{"above", "dir/a", "../../etc/passwd", "the link dir/a: it leaves the repository"},
		{"above, then back", "a", "../modules/main.hcl", "it leaves the repository"},
		{"above through another link", "dir/a", "up/../../x", "it leaves the repository"},
		{"nothing", "a", "b", "it leads to nothing"},
		{"through a file", "a", "main.hcl/x", "it leads to nothing"},
		{"itself", "a", "a", "or to itself"},
		{"its own directory", "dir/a", "../dir", "leads to a directory that holds it"},
		{"the root", "dir/a", "..", "leads to a directory that holds it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.repository.Tag("v1.0.0", w.repository.Commit(map[string]string{"main.hcl": "main", "dir/up": "-> ..", "dir/z": "z", tt.path: "-> " + tt.link}, nil), w.key)
			if tt.name != "its own directory" && tt.name != "above through another link" {
				w.repository.Tag("v1.0.0", w.repository.Commit(map[string]string{"main.hcl": "main", tt.path: "-> " + tt.link}, nil), w.key)
			}
			_, err := w.install("github.com/org/modules 1.0.0")
			w.wantError(err, tt.want)
		})
	}
}

// TestHostileTrees gives the names that a server would use to write elsewhere.
func TestHostileTrees(t *testing.T) {
	w := newWorld(t)
	blob := w.repository.Object("blob", "x")
	raw := func(mode, name, id string) string {
		body := mode + " " + name + "\x00"
		for i := 0; i < len(id); i += 2 {
			body += string([]byte{hexadecimal(id[i])<<4 | hexadecimal(id[i+1])})
		}
		return body
	}
	for name, tt := range map[string]struct{ tree, want string }{
		"parent":     {raw("100644", "..", blob), `a file with the name ".."`},
		"path":       {raw("100644", "../x", blob), `a file with the name "../x"`},
		"git":        {raw("100644", ".Git", blob), `a file with the name ".Git"`},
		"line":       {raw("100644", "a\nb", blob), `a file with the name "a\nb"`},
		"twice":      {raw("100644", "a", blob) + raw("100755", "a", blob), `two files with the name "a"`},
		"mode":       {raw("20000", "a", blob), `whose mode is "20000"`},
		"cut":        {raw("100644", "a", blob)[:20], "cannot read"},
		"wrong kind": {raw("40000", "a", blob), "cannot read"},
	} {
		t.Run(name, func(t *testing.T) {
			w := *w
			w.T = t
			w.repository.Tag("v1.0.0", w.repository.CommitOf(w.repository.Object("tree", tt.tree), nil), w.key)
			_, err := w.install("github.com/org/modules 1.0.0")
			// The git of the server or of the user may refuse it first.
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
	if entries, err := parseTree(blob, []byte(raw("100644", "a", blob)[:20])); err == nil {
		t.Errorf("got %v, want an error for a tree that is cut", entries)
	}
	// A submodule is another repository: it is left out.
	w.repository.Tag("v2.0.0", w.repository.CommitOf(w.repository.Object("tree", raw("100644", "a", blob)+raw("160000", "b", strings.Repeat("1", 40))), nil), w.key)
	w.mustInstall("github.com/org/modules 2.0.0")
	_, err := w.content("github.com/org/modules 2.0.0", "b/main.hcl")
	w.wantError(err, "github.com/org/modules@v2.0.0 has no b/main.hcl")
}

func hexadecimal(digit byte) byte { return byte(strings.IndexByte("0123456789abcdef", digit)) }

// TestSHA256 uses a repository whose objects have the other kind of names.
func TestSHA256(t *testing.T) {
	w := newWorld(t)
	w.repository = w.server.Repository("org/other", "--object-format=sha256")
	w.publish("v1.0.0")
	w.repository.Ref("refs/tags/v1.1.0", w.repository.Commit(files("signed commit"), w.key))
	w.mustInstall("github.com/org/other//nginx 1.0.0", "github.com/org/other//nginx 1.1.0")
	w.wantContent("github.com/org/other//nginx 1.1.0", "signed commit")
	if locks := w.locks(); len(locks[0].Commit) != 64 {
		t.Errorf("got %+v", locks[0])
	}
}

// TestSettingsOfTheUser runs nothing that a template, a hook or a filter of the
// user or of the repository would.
func TestSettingsOfTheUser(t *testing.T) {
	w := newWorld(t)
	w.repository.Tag("v1.0.0", w.repository.Commit(map[string]string{"a.bin": "pointer", ".gitattributes": "* filter=x text eol=crlf\n", "text": "a\nb\n"}, nil), w.key)
	ran := filepath.Join(t.TempDir(), "ran")
	hooks := t.TempDir()
	for _, hook := range []string{"reference-transaction", "post-checkout", "post-merge", "fsmonitor-watchman"} {
		if err := os.WriteFile(filepath.Join(hooks, hook), []byte("#!/bin/sh\necho "+hook+" >>"+ran+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	configuration, err := os.OpenFile(os.Getenv("GIT_CONFIG_GLOBAL"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = configuration.WriteString("[core]\n\thooksPath = " + hooks + "\n[init]\n\ttemplateDir = " + hooks + "\n[filter \"x\"]\n\tsmudge = echo filter >>" + ran + "\n")
	if err = errors.Join(err, configuration.Close()); err != nil {
		t.Fatal(err)
	}
	// These would make git work elsewhere.
	t.Setenv("GIT_DIR", w.repository.Dir)
	t.Setenv("GIT_TEMPLATE_DIR", hooks)
	w.mustInstall("github.com/org/modules 1.0.0")
	if text, err := os.ReadFile(ran); err == nil {
		t.Errorf("got %q, want nothing to run", text)
	}
	if got, err := w.content("github.com/org/modules 1.0.0", "text"); err != nil || got != "a\nb\n" {
		t.Errorf("got %q and %v, want the content of the commit", got, err)
	}
}

// TestWithoutAccess asks for a password: nothing blocks, and nothing shows the one
// that the configuration of git has.
func TestWithoutAccess(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	w.server.Handle("/org/modules/info/refs", func(out http.ResponseWriter, _ *http.Request) {
		out.Header().Set("WWW-Authenticate", `Basic realm="modules"`)
		out.WriteHeader(http.StatusUnauthorized)
	})
	started := time.Now()
	_, err := w.install(nginx + " 1.0.0")
	w.wantError(err, "cannot read https://github.com/org/modules\ngit: ")
	if took := time.Since(started); took > 20*time.Second {
		t.Errorf("it took %s", took)
	}

	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+strings.Replace(w.server.URL(), "https://", "https://me:hunter2@", 1)+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/org")
	_, err = w.install(nginx + " 1.0.0")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v, want an error without the password", err)
	}

	// The configuration of the user cannot allow another protocol.
	t.Setenv("GIT_CONFIG_KEY_0", "url.ext::sh -c echo% .insteadOf")
	t.Setenv("GIT_ALLOW_PROTOCOL", "ext")
	_, err = w.install(nginx + " 1.0.0")
	w.wantError(err, "'ext' not allowed")
}

func TestErrorText(t *testing.T) {
	var said tail
	_, _ = said.Write([]byte("fatal: \x1b[2Jcannot reach 'https://me:pass@word@git.example.org/x@y'\r\nremote: no\a\n"))
	if got, want := said.String(), "fatal: [2Jcannot reach 'https://git.example.org/x@y'\nremote: no"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	_, _ = said.Write(make([]byte, 5000))
	if len(said.kept) != 2000 {
		t.Errorf("got %d bytes, want the last ones", len(said.kept))
	}
}

func TestLockThatDoesNotFit(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	w.mustInstall(nginx + " 1.0.0")
	good := *w.locks()[0]
	for name, change := range map[string]func(*registry.ModuleLock){
		"path as a ref":    func(lock *registry.ModuleLock) { lock.Ref = ".." },
		"path as a commit": func(lock *registry.ModuleLock) { lock.Commit = "../../x" },
		"another version":  func(lock *registry.ModuleLock) { lock.Ref = "v1.1.0" },
	} {
		lock := good
		change(&lock)
		if err := (registry.Locked{Modules: []*registry.ModuleLock{&lock}}).Write(w.dir); err != nil {
			t.Fatal(err)
		}
		_, err := w.content(nginx+" 1.0.0", "nginx/main.hcl")
		if err == nil || !strings.Contains(err.Error(), "they do not fit") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	// A good version in the cache is not the one of a lock that names another
	// repository.
	lock := good
	lock.Repository = "github.com/org/other"
	if err := (registry.Locked{Modules: []*registry.ModuleLock{&lock}}).Write(w.dir); err != nil {
		t.Fatal(err)
	}
	_, err := w.content("github.com/org/other 1.0.0", "nginx/main.hcl")
	w.wantError(err, "not installed on this computer")
}

// TestInstallAtOnce runs several commands on a configuration, and on others that
// share the cache.
func TestInstallAtOnce(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	w.publish("v2.0.0")
	dirs := []string{w.dir, w.dir, w.dir, t.TempDir(), t.TempDir(), t.TempDir()}
	errs := make([]error, len(dirs))
	var group sync.WaitGroup
	for i, dir := range dirs {
		one := *w
		one.dir = dir
		group.Go(func() {
			sources := []string{nginx + " 1.0.0", nginx + " 2.0.0"}
			if i%2 == 0 {
				slices.Reverse(sources)
			}
			_, errs[i] = one.install(sources...)
		})
	}
	group.Wait()
	for i, dir := range dirs {
		if errs[i] != nil {
			t.Errorf("got %v", errs[i])
		}
		w.dir = dir
		w.wantContent(nginx+" 1.0.0", "v1.0.0")
		w.wantContent(nginx+" 2.0.0", "v2.0.0")
	}
	// For each version, three files, the commit and the tag.
	if cached := w.cached(); len(cached) != 10 {
		t.Errorf("got %v", cached)
	}
}

// TestCancelledInstall ends a command in the middle of a download, and starts
// again after another one was killed.
func TestCancelledInstall(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	left := make(chan struct{})
	w.server.Handle("/org/modules/git-upload-pack", func(_ http.ResponseWriter, in *http.Request) {
		// The end of the connection is only seen once the request is read.
		_, _ = io.Copy(io.Discard, in.Body)
		cancel()
		<-in.Context().Done()
		close(left)
	})
	w.change = func(i *Installer) { i.Context = ctx }
	_, err := w.install(nginx + " 1.0.0")
	w.wantError(err, "context canceled")
	select {
	case <-left:
	case <-time.After(10 * time.Second):
		t.Error("git still runs")
	}
	if cached := w.cached(); len(cached) > 0 {
		t.Errorf("got %v, want nothing in the cache", cached)
	}

	remains := filepath.Join(os.Getenv(registry.CacheVariable), "modules", repository+"@", ".tmp-1", "git")
	if err := os.MkdirAll(remains, 0o700); err != nil {
		t.Fatal(err)
	}
	w.server.Handle("/org/modules/git-upload-pack", nil)
	w.change = nil
	w.mustInstall(nginx + " 1.0.0")
	if _, err := os.Stat(remains); !os.IsNotExist(err) {
		t.Errorf("got %v, want what was left to be removed", err)
	}
}

func TestWithoutGit(t *testing.T) {
	w := newWorld(t)
	w.publish("v1.0.0")
	w.mustInstall(nginx + " 1.0.0")
	t.Setenv("PATH", t.TempDir())
	// Only an installation needs it.
	w.wantContent(nginx+" 1.0.0", "v1.0.0")
	w.mustInstall(nginx + " 1.0.0")
	_, err := w.install(nginx + " 2.0.0")
	w.wantError(err, "git is needed to install remote modules")
}

type noInput struct{ io.Writer }

func (noInput) Close() error { return nil }

// TestObjectThatChanged reads an object that does not hold what its name tells.
func TestObjectThatChanged(t *testing.T) {
	const id = "ce013625030ba8dba906f756967f9e9ca394464a"
	for content, want := range map[string]string{"hello\n": "", "Hello\n": "does not hold what its name tells"} {
		from := &objects{input: noInput{io.Discard}, output: bufio.NewReader(strings.NewReader(id + " blob 6\n" + content + "\n"))}
		_, body, err := from.read(id, 100)
		if want == "" && (err != nil || string(body) != content) || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("got %q and %v, want %q", body, err, want)
		}
	}
}
