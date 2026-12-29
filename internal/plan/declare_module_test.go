// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource/resourcetest"
)

func TestModuleThenPlan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	for _, family := range resourcetest.Families {
		t.Run(family, func(t *testing.T) {
			f := newFound(t, family)
			f.give()
			dir := filepath.Join(f.configuration, "tool")
			call, err := f.discover(foundHost).WriteModule(dir, "./tool")
			f.check(err)
			got := f.wantAdopted(foundHost, call)
			if len(got) != 13 || got[0] != "module.tool.directory.systemd_system_tool_service_d" {
				t.Errorf("got %q", got)
			}
			f.check(filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if info, err := entry.Info(); err != nil || info.Mode().Perm()&0o077 != 0 {
					t.Errorf("%s: got %v (%v), want what only the user can read", path, info.Mode(), err)
				}
				if entry.IsDir() {
					return nil
				}
				content, err := os.ReadFile(path)
				if strings.Contains(string(content), "hunter2") {
					t.Errorf("got a secret in %s", path)
				}
				return err
			}))
		})
	}
}

func TestModuleOfStrangeFiles(t *testing.T) {
	f := newFound(t, "apt")
	for name, content := range strange {
		f.add("/etc/tool/contents/"+name, content)
	}
	for _, name := range strangeNames {
		f.add("/etc/tool/names/"+name, "a\n")
	}
	f.give()
	dir := filepath.Join(f.configuration, "tool")
	call, err := f.discover(foundHost).WriteModule(dir, "./tool")
	f.check(err)
	if got := f.wantAdopted(foundHost, call); len(got) != 13+2+len(strange)+len(strangeNames) {
		t.Errorf("got %d resources: %q", len(got), got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "files/etc/tool/names"))
	f.check(err)
	for _, entry := range entries {
		if strings.ContainsAny(entry.Name(), " \"$%{}\n\x1b\\é") {
			t.Errorf("got the file %q", entry.Name())
		}
	}
	if len(entries) != len(strangeNames) {
		t.Errorf("got %d files, want %d", len(entries), len(strangeNames))
	}
}

func TestModuleUsedNames(t *testing.T) {
	f := newFound(t, "apt")
	f.check(os.Mkdir(filepath.Join(f.configuration, "other"), 0o700))
	f.check(os.WriteFile(filepath.Join(f.configuration, "other", "main.hcl"), nil, 0o600))
	used := foundHost + "module \"tool\" { source = \"./other\" }\nvariable \"tool_tool_conf_content\" { default = \"\" }\n"
	call, err := f.discover(used).WriteModule(filepath.Join(f.configuration, "tool"), "./tool")
	f.check(err)
	for _, want := range []string{"module \"tool_web\"", "= var.tool_tool_conf_web_content"} {
		if !strings.Contains(call, want) {
			t.Errorf("got no %s in:\n%s", want, call)
		}
	}
	f.load(used, call)
}

func TestWriteModuleRefusesWhatExists(t *testing.T) {
	f := newFound(t, "apt")
	discovery := f.discover(foundHost)
	parent := t.TempDir()
	directory, link, broken := filepath.Join(parent, "directory"), filepath.Join(parent, "link"), filepath.Join(parent, "broken")
	f.check(os.Mkdir(directory, 0o700))
	f.check(os.Symlink(directory, link))
	f.check(os.Symlink(filepath.Join(parent, "nowhere"), broken))
	for _, dir := range []string{directory, link, broken, filepath.Join(parent, "missing", "a")} {
		if _, err := discovery.WriteModule(dir, "./a"); err == nil {
			t.Errorf("%s was written", dir)
		}
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Errorf("got %v (%v), want nothing", entries, err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 3 {
		t.Errorf("got %v (%v), want nothing else", entries, err)
	}
	if _, err := (&Discovery{used: discovery.used}).WriteModule(filepath.Join(parent, "empty"), "./empty"); err == nil {
		t.Error("an empty module was written")
	}
}

func TestWriteInside(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "dir")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.Symlink(parent, filepath.Join(dir, "link")), os.WriteFile(filepath.Join(dir, "there"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../a", "files/../../a", filepath.Join(parent, "a"), "link/a", "there"} {
		if err := writeInside(dir, map[string]string{name: "a"}); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	if _, err := os.Stat(filepath.Join(parent, "a")); err == nil {
		t.Error("a file was written out of the directory")
	}
	for _, from := range []string{"/../a", "/a/../../b", "/.", "/a/ /b", "/"} {
		if name := contentPath(from); !filepath.IsLocal(name) || strings.Contains(name, "..") {
			t.Errorf("%q: got %q", from, name)
		}
	}
}
