// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCommands puts scripts in place of the commands of a machine. Their
// directory is in $FAKE.
func fakeCommands(t *testing.T, scripts map[string]string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// forgetLists makes the next installation update the lists of packages again.
func forgetLists() {
	updated.Lock()
	defer updated.Unlock()
	clear(updated.roots)
}

// lifecycle installs a package, changes its version and removes it.
func lifecycle(t *testing.T, name, latest, older string) {
	t.Helper()
	steps := []struct {
		change func() error
		want   string
	}{
		{func() error { return nil }, ""},
		{func() error { return Package{}.Write("/", declared(map[string]string{"name": name})) }, latest},
		{func() error { return Package{}.Write("/", declared(map[string]string{"name": name, "version": older})) }, older},
		{func() error { return Package{}.Delete("/", name) }, ""},
	}
	for i, step := range steps {
		if older == "" && i == 2 { // Only one version is offered.
			continue
		}
		if err := step.change(); err != nil {
			t.Fatal(err)
		}
		got, err := Package{}.Read("/", name)
		if err != nil || (got == nil) != (step.want == "") || got != nil && got.Attributes["version"] != step.want {
			t.Fatalf("step %d: got %+v (%v), want the version %q", i, got, err, step.want)
		}
	}
}

// wantRefused checks the error of an installation that must not be done.
func wantRefused(t *testing.T, dir string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "version")); err == nil {
		t.Error("the package was installed")
	}
}

// fakeApt knows one package, tool, whose version is in $FAKE/version once it
// is installed, and whose files are in $FAKE/files. The status that dpkg gives it is in
// $FAKE/status, and what dpkg makes of it in $FAKE/configured.
func fakeApt(t *testing.T) (dir string) {
	t.Helper()
	forgetLists()
	former := dpkgJournal
	t.Cleanup(func() { dpkgJournal = former })
	dpkgJournal = t.TempDir()
	return fakeCommands(t, map[string]string{
		"dpkg-query": `for name; do :; done
[ "$name" != dpkg ] || { echo "installed 1"; exit; }
[ "$name" = tool ] && [ -f "$FAKE/version" ] || { echo "no packages found" >&2; exit 1; }
case $1 in
--show) echo "$(cat "$FAKE/status" 2>/dev/null || echo installed) $(cat "$FAKE/version")" ;;
--listfiles) printf '/.\ndiverted by other to: /x\n'; cat "$FAKE/files" ;;
esac
`,
		"dpkg": `echo "dpkg $*" >>"$FAKE/log"
[ -f "$FAKE/configured" ] || { echo "dependency problems" >&2; exit 1; }
mv "$FAKE/configured" "$FAKE/status"
`,
		"apt-get": `for name; do :; done
echo "$*" >>"$FAKE/log"
case " $* " in
*" --simulate "*)
  [ ! -f "$FAKE/simulation" ] || { cat "$FAKE/simulation"; exit; }
  case " $* " in *" install "*) echo "Inst tool (2.0 Debian)" ;; *) echo "Remv tool [2.0]" ;; esac ;;
*" install "*) rm -f "$FAKE/status"; case $name in *=*) echo "${name#*=}" ;; *) echo 2.0 ;; esac >"$FAKE/version" ;;
*" remove "*) rm "$FAKE/version" ;;
esac
`,
	})
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPackageLifecycle(t *testing.T) {
	dir := fakeApt(t)
	file, link := filepath.Join(dir, "a file"), filepath.Join(dir, "link")
	write(t, file, "hello")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "files"), strings.Join([]string{file, link, "/zzz"}, "\n")+"\n")

	if got, err := (Package{}).Read("/", "tool"); err != nil || got != nil {
		t.Fatalf("got %v (%v), want no package", got, err)
	}
	latest, pinned := declared(map[string]string{"name": "tool"}), declared(map[string]string{"name": "tool", "version": "1.0"})
	if err := (Package{}).Write("/", latest); err != nil {
		t.Fatal(err)
	}
	got, err := Package{}.Read("/", "tool")
	if err != nil || !got.Satisfies(latest) || got.Satisfies(pinned) || got.Attributes["version"] != "2.0" {
		t.Fatalf("got %+v (%v)", got, err)
	}
	want := fmt.Sprintf("2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824 0600 %s\n"+
		"link:34a04005bcaf206eec990bd9637d9fdb6725e0a0c0d4aebf003f17f4c956eb5c - %s\nmissing - /zzz\n", file, link)
	if string(got.Content) != want {
		t.Errorf("got the files:\n%s\nwant:\n%s", got.Content, want)
	}
	if err := (Package{}).Write("/", pinned); err != nil {
		t.Fatal(err)
	}
	if got, err := (Package{}).Read("/", "tool"); err != nil || !got.Satisfies(pinned) {
		t.Errorf("got %+v (%v), want the version 1.0", got, err)
	}
	if err := (Package{}).Delete("/", "tool"); err != nil {
		t.Fatal(err)
	}
	if got, err := (Package{}).Read("/", "tool"); err != nil || got != nil {
		t.Errorf("got %v (%v), want no package", got, err)
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil || strings.Count(string(log), " update\n") != 1 {
		t.Errorf("got %q (%v), want the lists to be updated once", log, err)
	}
}

func TestPackageRefusesOtherChanges(t *testing.T) {
	tests := []struct{ name, simulation, want string }{
		{"removes another one", "Remv ssh [1]\nInst tool (2.0)\n", "would also remove ssh"},
		{"provided by another one", "Inst other (2.0)\n", "no package named tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeApt(t)
			write(t, filepath.Join(dir, "simulation"), tt.simulation)
			err := Package{}.Write("/", declared(map[string]string{"name": "tool"}))
			wantRefused(t, dir, err, tt.want)
		})
	}
}

func TestPackageArguments(t *testing.T) {
	arguments := Package{}.Arguments()
	for value, valid := range map[string]bool{"nginx": true, "g++": true, "libc6:amd64": true, "ImageMagick": true, "mod_ssl": true, "_x": false, "nginx-": false, "-y": false, "a b": false, "*": false} {
		if got := arguments["name"].Check(value) == ""; got != valid {
			t.Errorf("name %q: got valid %t, want %t", value, got, valid)
		}
	}
	for value, valid := range map[string]bool{"1:2.0-1+deb13u1~x": true, "2.0^git1-3.el10_1": true, "-y": false, "1 2": false} {
		if got := arguments["version"].Check(value) == ""; got != valid {
			t.Errorf("version %q: got valid %t, want %t", value, got, valid)
		}
	}
	if (Package{}).Removable(true) || !(Package{}).Removable(false) {
		t.Error("only a package that tofa installed is removed")
	}
}

func TestWithoutFiles(t *testing.T) {
	content := []byte("aa 0644 /etc/a b\nbb 0644 /etc/c\n")
	if got := WithoutFiles(content, map[string]bool{"/etc/a b": true}); string(got) != "bb 0644 /etc/c\n" {
		t.Errorf("got %q", got)
	}
}

// TestInterruptedPackage ends an installation that was stopped on the way.
func TestInterruptedPackage(t *testing.T) {
	tests := []struct {
		name, status, configured, simulation, version string
		journal                                       bool
		// apt tells what apt-get does after that, empty when nothing is left to do.
		apt string
	}{
		{"unpacked", "unpacked", "installed", "", "", true, ""},
		{"half configured", "half-configured", "triggers-awaited", "", "2.0", true, ""},
		{"another version", "unpacked", "installed", "", "1.0", true, "install --allow-downgrades tool=1.0"},
		{"without what it needs", "unpacked", "", "Inst other (1)\nConf other (1)\nConf tool (2.0)\n", "", true, "install tool"},
		{"half unpacked", "half-installed", "half-installed", "Inst tool [2.0] (2.0)\nConf tool (2.0)\n", "", true, "install --reinstall tool"},
		{"without a journal", "half-configured", "", "Conf tool (2.0)\n", "", false, "install tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeApt(t)
			write(t, filepath.Join(dir, "files"), "")
			write(t, filepath.Join(dir, "version"), "2.0")
			write(t, filepath.Join(dir, "status"), tt.status)
			if tt.journal {
				write(t, filepath.Join(dpkgJournal, "0001"), "")
			}
			for name, content := range map[string]string{"configured": tt.configured, "simulation": tt.simulation} {
				if content != "" {
					write(t, filepath.Join(dir, name), content)
				}
			}
			if got, err := (Package{}).Read("/", "tool"); err != nil || got != nil {
				t.Fatalf("got %+v (%v), want a package that is not installed", got, err)
			}
			wanted := map[string]string{"name": "tool"}
			if tt.version != "" {
				wanted["version"] = tt.version
			}
			if err := (Package{}).Write("/", declared(wanted)); err != nil {
				t.Fatal(err)
			}
			if got, err := (Package{}).Read("/", "tool"); err != nil || got == nil || !got.Satisfies(declared(wanted)) {
				t.Errorf("got %+v (%v), want the package", got, err)
			}
			log, err := os.ReadFile(filepath.Join(dir, "log"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(string(log), "dpkg --force-confdef --force-confold --configure --pending\n") != tt.journal {
				t.Errorf("got %q, want dpkg to end first what it began: %v", log, tt.journal)
			}
			if tt.apt == "" && strings.Contains(string(log), "install") || !strings.Contains(string(log), tt.apt+"\n") {
				t.Errorf("got %q, want %q", log, tt.apt)
			}
		})
	}
}
