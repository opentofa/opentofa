// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const publicKey = "-----BEGIN PGP PUBLIC KEY BLOCK-----\nabc\n-----END PGP PUBLIC KEY BLOCK-----"

func TestRepositoryFiles(t *testing.T) {
	tests := []struct {
		name   string
		fake   func(*testing.T) string
		object map[string]string
		want   string
		refuse map[string]string
	}{
		{"apt", fakeApt, map[string]string{"url": "https://example.com/debian", "suites": "stable", "components": "contrib,main"},
			"Types: deb\nURIs: https://example.com/debian\nSuites: stable\nComponents: contrib main\nSigned-By: /etc/apt/keyrings/tool.asc\n",
			map[string]string{"url": "https://example.com"}},
		{"dnf", fakeDnf, map[string]string{"url": "https://example.com/rpm"},
			"[tool]\nname=tool\nbaseurl=https://example.com/rpm\nenabled=1\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-tool\n",
			map[string]string{"url": "https://example.com", "suites": "stable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.fake(t)
			files, err := filesOf("/", "tool")
			if err != nil {
				t.Fatal(err)
			}
			tt.object["name"], tt.refuse["name"] = "tool", "tool"
			object := Repository{}.Object(tt.object)
			got, err := files.write(object.Attributes, files.key)
			if err != nil || got != "# Managed by tofa.\n"+tt.want {
				t.Errorf("got %q (%v), want %q", got, err, tt.want)
			}
			if _, err := files.write(Repository{}.Object(tt.refuse).Attributes, files.key); err == nil {
				t.Error("got no error")
			}
		})
	}
	fakePacman(t)
	if _, err := (Repository{}).Read("/", "tool"); err == nil || !strings.Contains(err.Error(), "not those of this machine") {
		t.Errorf("got %v, want pacman to be refused", err)
	}
}

func TestRepository(t *testing.T) {
	// The commands of the package manager run in the root directory.
	fakeApt(t)
	root := t.TempDir()
	fakeCommands(t, map[string]string{"chroot": "shift; exec \"$@\"\n"})
	if err := os.MkdirAll(filepath.Join(root, "etc", "apt", "sources.list.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://example.com/1", "https://example.com/2"} {
		want := Repository{}.Object(map[string]string{"name": "tool", "url": url, "suites": "a,b", "key": publicKey})
		if err := (Repository{}).Write(root, want); err != nil {
			t.Fatal(err)
		}
		if got, err := (Repository{}).Read(root, "tool"); err != nil || !got.Equal(want) {
			t.Errorf("got %+v (%v), want %+v", got, err, want)
		}
	}
	if err := (Repository{}).Delete(root, "tool"); err != nil {
		t.Fatal(err)
	}
	if left, err := filepath.Glob(filepath.Join(root, "etc", "apt", "*", "*")); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want no file", left, err)
	}
	if got, err := (Repository{}).Read(root, "tool"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want no repository", got, err)
	}
	if (Repository{}).Arguments()["key"].Check("abc") == "" {
		t.Error("a text that is not a key is accepted")
	}
	// A line break would add a field to the file, such as Trusted: yes.
	for _, name := range []string{"suites", "components"} {
		check := (Repository{}).Arguments()[name].Check
		for value, valid := range map[string]bool{"stable": true, "bookworm-security,stable": true, "./": true, "stable\nTrusted: yes": false, "main contrib": false, "a\x00": false} {
			if got := check(value) == ""; got != valid {
				t.Errorf("%s = %q: got %v, want %v", name, value, got, valid)
			}
		}
	}
}
