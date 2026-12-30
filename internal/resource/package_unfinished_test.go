// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noteElsewhere has the installations noted in a temporary directory.
func noteElsewhere(t *testing.T) {
	t.Helper()
	former, sync := unfinishedInstalls, writeDisks
	t.Cleanup(func() { unfinishedInstalls, writeDisks = former, sync })
	writeDisks = func() {}
	unfinishedInstalls = filepath.Join(t.TempDir(), "packages")
}

// The packages of these machines are in $FAKE/db, with a name and a version on each line.
// Tool needs dep. A command that $FAKE/stop names kills the installation,
// once both packages are there.
const (
	stopped = `if [ -f "$FAKE/stop" ]; then rm "$FAKE/stop"; kill -9 $$; fi
`
	databaseOfDnf = `echo "rpm $*" >>"$FAKE/log"
for name; do :; done
[ "$name" != rpm ] || { echo "rpm 4"; exit; }
case "$*" in
*--erase*)
  for one; do case $one in *.noarch) grep -v " $(echo "$one" | sed 's/^[a-z]*-//; s/.noarch//')\$" "$FAKE/db" >"$FAKE/new"; grep -v "^${one%%-*} " "$FAKE/db" >>"$FAKE/new"; sort -u "$FAKE/new" >"$FAKE/db" ;; esac; done ;;
*FILEDIGESTS*) echo "1 - $FAKE/etc" ;;
*FILENAMES*) ;;
*NVRA*) sed 's/^\([a-z]*\) \(.*\)/\1 \1-\2.noarch/' "$FAKE/db" ;;
*--all*) cat "$FAKE/db" ;;
*) grep "^$name " "$FAKE/db" || { echo "package $name is not installed"; exit 1; } ;;
esac
`
	managerOfDnf = `echo "dnf $*" >>"$FAKE/log"
for name; do :; done
case " $* " in
*" repoquery "*) printf 'tool 1-1\ntool 2-1\n' ;;
*" --assumeno "*) printf 'Installing:\n Package  Arch\n tool  noarch  2-1\nInstalling dependencies:\n dep  noarch  2-1\n'; echo "Operation aborted." >&2; exit 1 ;;
*" reinstall "*) cp "$FAKE/packaged" "$FAKE/etc.rpmnew" ;;
*" install "*)
  [ ! -f "$FAKE/refused" ] || { echo "no space" >&2; exit 1; }
  [ -f "$FAKE/slim" ] || [ "$name" = dep ] || echo "dep 2-1" >>"$FAKE/db"
  [ "$name" != dep ] || echo "dep 2-1" >>"$FAKE/db"
  [ "$name" = dep ] || echo "tool 2-1" >>"$FAKE/db"
  sort -u "$FAKE/db" -o "$FAKE/db"
  [ ! -f "$FAKE/failed" ] || { rm "$FAKE/failed"; echo "no space" >&2; exit 1; }
  ` + stopped + `
  cp "$FAKE/packaged" "$FAKE/etc.rpmnew"
  # What is new replaces the former version.
  for one in dep tool; do ! grep -q "^$one 2-1" "$FAKE/db" || { grep -v "^$one 1-1" "$FAKE/db" >"$FAKE/new"; mv "$FAKE/new" "$FAKE/db"; }; done ;;
esac
`
)

// stoppable is a machine with dnf whose installations can be stopped, with these
// packages.
func stoppable(t *testing.T, packages string) (dir string) {
	t.Helper()
	forgetLists()
	noteElsewhere(t)
	return withPackages(t, packages, map[string]string{"dpkg-query": "exit 1\n", "rpm": databaseOfDnf, "dnf": managerOfDnf})
}

func withPackages(t *testing.T, packages string, scripts map[string]string) (dir string) {
	t.Helper()
	dir = fakeCommands(t, scripts)
	write(t, filepath.Join(dir, "db"), packages)
	write(t, filepath.Join(dir, "packaged"), "setting = 1\n")
	return dir
}

// stop starts an installation that is killed once the packages look installed.
func stop(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "stop"), "")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("got %v, want an installation that is stopped", err)
	}
	if err := os.Remove(filepath.Join(dir, "log")); err != nil {
		t.Fatal(err)
	}
}

// TestUnfinishedInstallation ends an installation that was stopped once rpm had both
// packages as installed.
func TestUnfinishedInstallation(t *testing.T) {
	const erase = "rpm --erase --justdb --nodeps --noscripts --notriggers dep-2-1.noarch tool-2-1.noarch\n"
	for _, before := range []string{"", "dep 1-1\n"} {
		t.Run(before, func(t *testing.T) {
			endUnfinished(t, stoppable(t, before+"other 1-1\n"), before != "", erase, "reinstall")
		})
	}
}

// endUnfinished stops an installation on a machine, then ends it. The dependency may
// have been there before. Want and never are what the second one does, or not.
func endUnfinished(t *testing.T, dir string, depended bool, want, never string) {
	t.Helper()
	stop(t, dir)
	// Its configuration file did not reach the disk.
	write(t, filepath.Join(dir, "etc"), "")
	for _, name := range []string{"tool", "dep"} {
		if got, err := (Package{}).Read("/", name); err != nil || got != nil {
			t.Errorf("got %+v (%v), want %s not to be installed", got, err, name)
		}
	}
	// The dependency came with the installation, unless it was there before.
	if all, err := (Package{}).Installed("/"); err != nil || (all["dep"] != "") != depended || all["tool"] != "" || all["other"] == "" {
		t.Errorf("got %v (%v), want what was there before", all, err)
	}
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err != nil {
		t.Fatal(err)
	}
	if got, err := (Package{}).Read("/", "tool"); err != nil || got == nil || got.Attributes["version"] != "2-1" {
		t.Errorf("got %+v (%v), want the package", got, err)
	}
	if got := contentOf(t, filepath.Join(dir, "db")); got != "dep 2-1\nother 1-1\ntool 2-1\n" && got != "other 1-1\ndep 2-1\ntool 2-1\n" {
		t.Errorf("got the packages %q", got)
	}
	if log := contentOf(t, filepath.Join(dir, "log")); !strings.Contains(log, want) || strings.Contains(log, never) {
		t.Errorf("got:\n%s\nwant %q and not %q", log, want, never)
	}
	if got := contentOf(t, filepath.Join(dir, "etc")); got != "setting = 1\n" {
		t.Errorf("got the configuration %q, want the one of the package", got)
	}
	if left, err := os.ReadDir(unfinishedInstalls); err != nil || len(left) != 0 {
		t.Errorf("got %v (%v), want nothing left to end", left, err)
	}
}

// TestUnfinishedUpgrade has an upgrade that was stopped after its former version was
// removed: rpm must not forget the package.
func TestUnfinishedUpgrade(t *testing.T) {
	dir := stoppable(t, "dep 1-1\ntool 1-1\n")
	stop(t, dir)
	write(t, filepath.Join(dir, "db"), "dep 2-1\ntool 1-1\ntool 2-1\n")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err != nil {
		t.Fatal(err)
	}
	log := contentOf(t, filepath.Join(dir, "log"))
	if !strings.Contains(log, "--notriggers tool-2-1.noarch\n") || !strings.Contains(log, " reinstall dep-2-1.noarch\n") {
		t.Errorf("got:\n%s\nwant tool upgraded again and dep installed again", log)
	}
}

// TestUnfinishedDependency has a package that no longer needs what it brought when it
// was stopped, and whose files are there.
func TestUnfinishedDependency(t *testing.T) {
	dir := stoppable(t, "")
	stop(t, dir)
	write(t, filepath.Join(dir, "slim"), "")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err != nil {
		t.Fatal(err)
	}
	if got := contentOf(t, filepath.Join(dir, "db")); got != "dep 2-1\ntool 2-1\n" {
		t.Errorf("got the packages %q, want none forgotten", got)
	}
}

// TestRefusedInstallation has nothing to end when dnf did nothing.
func TestRefusedInstallation(t *testing.T) {
	dir := stoppable(t, "")
	write(t, filepath.Join(dir, "refused"), "")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err == nil {
		t.Error("got no error")
	}
	if left, err := os.ReadDir(unfinishedInstalls); err != nil || len(left) != 0 {
		t.Errorf("got %v (%v), want nothing to end", left, err)
	}
}

// TestFailedInstallation has an installation that dnf ends itself, on the way.
func TestFailedInstallation(t *testing.T) {
	dir := stoppable(t, "")
	write(t, filepath.Join(dir, "failed"), "")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err == nil {
		t.Error("got no error")
	}
	if got, err := (Package{}).Read("/", "tool"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want a package that is not installed", got, err)
	}
}

// TestCompleteFile only replaces what is the beginning of the file of the package.
func TestCompleteFile(t *testing.T) {
	for _, tt := range []struct {
		name string
		// Each one is a content, or a link when it starts with an arrow. None is there when it is empty.
		have, packaged, want string
	}{
		{"cut short", "set", "setting = 1", "setting = 1"},
		{"changed", "setting = 2", "setting = 1", "setting = 2"},
		{"nothing next to it", "set", "", "set"},
		{"a link", "->/elsewhere", "", "->/elsewhere"},
		{"a link, and another one next to it", "->/elsewhere", "->/new", "->/elsewhere"},
		{"a file, and a link next to it", "set", "->/new", "set"},
		{"nothing", "", "setting = 1", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "a.conf")
			for at, text := range map[string]string{path: tt.have, path + ".rpmnew": tt.packaged} {
				if target, isLink := strings.CutPrefix(text, "->"); isLink {
					if err := os.Symlink(target, at); err != nil {
						t.Fatal(err)
					}
				} else if text != "" {
					write(t, at, text)
				}
			}
			if err := completeFile(root, "/a.conf", ".rpmnew"); err != nil {
				t.Fatal(err)
			}
			got := ""
			if target, err := os.Readlink(path); err == nil {
				got = "->" + target
			} else if text, err := os.ReadFile(path); err == nil {
				got = string(text)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
