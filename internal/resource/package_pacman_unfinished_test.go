// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const managerOfPacman = `echo "pacman $*" >>"$FAKE/log"
for name; do :; done
case " $* " in
" --query ") cat "$FAKE/db" ;;
*" --explicit "*) cat "$FAKE/explicit" 2>/dev/null ;;
*" --sync --info "*) printf 'Name    : tool\nVersion : 2-1\n' ;;
*" --info "*) printf 'Name : x\nBackup Files : %s [modified]\n' "$FAKE/etc" ;;
*" --list "*) ;;
*" --query "*) [ "$name" != pacman ] || { echo "pacman 7"; exit; }; grep "^$name " "$FAKE/db" || { echo "error: package '$name' was not found" >&2; exit 1; } ;;
*" --print "*) [ ! -f "$FAKE/half" ] || ! grep -q "^tool " "$FAKE/db" || { echo "error: failed to prepare transaction" >&2; exit 1; }
  printf 'dep 2-1\ntool 2-1\n' ;;
*" --dbonly "*) for one in dep tool; do case " $* " in *" $one "*) grep -v "^$one " "$FAKE/db" >"$FAKE/new"; mv "$FAKE/new" "$FAKE/db" ;; esac; done ;;
*" --database "*) ;;
*" --sync "*)
  [ ! -f "$FAKE/lock/db.lck" ] || { echo "error: could not lock database: File exists" >&2; exit 1; }
  [ ! -f "$FAKE/corrupted" ] || { rm "$FAKE/corrupted"; echo "error: failed to commit transaction (invalid or corrupted package)" >&2; exit 1; }
  if [ -f "$FAKE/conflicts" ]; then case " $* " in
  *" --overwrite "*) ;;
  *) { echo "error: failed to commit transaction (conflicting files)"; cat "$FAKE/conflicts"; } >&2; exit 1 ;;
  esac; fi
  if [ -f "$FAKE/early" ]; then rm "$FAKE/early"; mkdir -p "$FAKE/lock"; : >"$FAKE/lock/db.lck"; chmod 0 "$FAKE/lock/db.lck"; kill -9 $$; fi
  { grep -v "^dep \\|^tool " "$FAKE/db"; printf 'dep 2-1\ntool 2-1\n'; } >"$FAKE/new"; mv "$FAKE/new" "$FAKE/db"
  if [ -f "$FAKE/stop" ]; then mkdir -p "$FAKE/lock"; : >"$FAKE/lock/db.lck"; chmod 0 "$FAKE/lock/db.lck"; fi
  ` + stopped + `
  cp "$FAKE/packaged" "$FAKE/etc.pacnew" ;;
esac
`

// stoppablePacman is a machine with pacman whose installations can be stopped, with
// these packages.
func stoppablePacman(t *testing.T, packages string) (dir string) {
	t.Helper()
	noteElsewhere(t)
	dir = withPackages(t, packages, map[string]string{"dpkg-query": "exit 1\n", "rpm": "echo 'package rpm is not installed'; exit 1\n", "pacman": managerOfPacman})
	formerData, formerProcesses := pacmanData, processes
	t.Cleanup(func() { pacmanData, processes = formerData, formerProcesses })
	pacmanData, processes = filepath.Join(dir, "lock"), seenProcesses(t, firstNamespace)
	return dir
}

// seenProcesses is what the kernel shows of one process, that has some files open.
func seenProcesses(t *testing.T, namespace string, open ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"self/ns", "7/fd"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{"self/ns/pid": namespace}
	for i, path := range open {
		links[fmt.Sprintf("7/fd/%d", i)] = path
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestUnfinishedPacman ends an installation that was stopped once pacman had both
// packages as installed.
func TestUnfinishedPacman(t *testing.T) {
	for _, tt := range []struct{ before, want, never string }{
		{"", "pacman --remove --dbonly --noscriptlet --nodeps --nodeps --noconfirm --noprogressbar dep tool\n", "--asdeps"},
		{"dep 1-1\n", "pacman --database --asdeps dep\n", "--overwrite"},
	} {
		t.Run(tt.before, func(t *testing.T) {
			dir := stoppablePacman(t, tt.before+"other 1-1\n")
			// Pacman does not tell what it would do of a half unpacked package.
			write(t, filepath.Join(dir, "half"), "")
			endUnfinished(t, dir, tt.before != "", tt.want, tt.never)
		})
	}
}

// TestConflictOfPacman has a file of the machine in the way of a package.
func TestConflictOfPacman(t *testing.T) {
	dir := stoppablePacman(t, "")
	write(t, filepath.Join(dir, "conflicts"), "tool: /etc/mine exists in filesystem\n")
	for range 2 {
		if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err == nil || !strings.Contains(err.Error(), "/etc/mine") {
			t.Errorf("got %v, want the conflict", err)
		}
	}
	if left, err := os.ReadDir(unfinishedInstalls); err != nil || len(left) != 0 {
		t.Errorf("got %v (%v), want nothing to end", left, err)
	}
	if log := contentOf(t, filepath.Join(dir, "log")); strings.Contains(log, "--overwrite") {
		t.Errorf("got %q, want no file replaced", log)
	}
}

// TestHalfUnpacked has files that pacman unpacked before it was stopped, and that it
// then finds in its way.
func TestHalfUnpacked(t *testing.T) {
	const ours = "tool: /opt/a exists in filesystem\ndep: /opt/b exists in filesystem\n"
	for conflicts, overwritten := range map[string]bool{
		ours: true,
		ours + "tool: /etc/c exists in filesystem (owned by other)\n": false,
		ours + "third: /etc/c exists in filesystem\n":                 false,
	} {
		dir := stoppablePacman(t, "")
		stop(t, dir)
		write(t, filepath.Join(dir, "conflicts"), conflicts)
		err := Package{}.Write("/", declared(map[string]string{"name": "tool"}))
		if log := contentOf(t, filepath.Join(dir, "log")); strings.Contains(log, "--overwrite") != overwritten || (err == nil) != overwritten {
			t.Errorf("%q: got %v, want the files replaced: %t", conflicts, err, overwritten)
		}
		if err == nil {
			continue
		}
		if !strings.Contains(err.Error(), "was interrupted") || !strings.Contains(err.Error(), "exists in filesystem") {
			t.Errorf("got %v, want why it is not ended", err)
		}
		// It can still be ended, although pacman forgot the packages.
		write(t, filepath.Join(dir, "conflicts"), ours)
		if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err != nil {
			t.Error(err)
		}
	}
}

// TestStoppedDownload has nothing but the lock left.
func TestStoppedDownload(t *testing.T) {
	dir := stoppablePacman(t, "")
	write(t, filepath.Join(dir, "early"), "")
	for _, want := range []string{"killed", ""} {
		err := Package{}.Write("/", declared(map[string]string{"name": "tool"}))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestCorruptedPackage(t *testing.T) {
	dir := stoppablePacman(t, "")
	write(t, filepath.Join(dir, "corrupted"), "")
	if err := (Package{}).Write("/", declared(map[string]string{"name": "tool"})); err != nil {
		t.Errorf("got %v, want the package to be downloaded again", err)
	}
}

// TestLockOfPacman only removes a lock that nothing can hold.
func TestLockOfPacman(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, lock string)
		want   string
	}{
		{"left", func(*testing.T, string) {}, ""},
		{"held", func(t *testing.T, lock string) { processes = seenProcesses(t, firstNamespace, "/dev/null", lock) }, "in the process 7: try again"},
		{"in a container", func(t *testing.T, _ string) { processes = seenProcesses(t, "pid:[4026532001]") }, "could not lock database"},
		{"unknown processes", func(t *testing.T, _ string) {
			if err := os.RemoveAll(filepath.Join(processes, "7/fd")); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(processes, "7/fd"), "")
		}, "could not lock database"},
		{"made by hand", func(t *testing.T, lock string) {
			if err := os.Chmod(lock, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "could not lock database"},
		{"older than the installation", func(t *testing.T, lock string) {
			info, err := os.Stat(lock)
			if err != nil {
				t.Fatal(err)
			}
			before := info.ModTime().Add(-time.Hour)
			if err := os.Chtimes(lock, before, before); err != nil {
				t.Fatal(err)
			}
		}, "could not lock database"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := stoppablePacman(t, "")
			stop(t, dir)
			lock := filepath.Join(dir, "lock", "db.lck")
			tt.change(t, lock)
			err := Package{}.Write("/", declared(map[string]string{"name": "tool"}))
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			if _, err := os.Lstat(lock); (err == nil) != (tt.want != "") {
				t.Errorf("got %v, want the lock to stay: %t", err, tt.want != "")
			}
		})
	}
}
