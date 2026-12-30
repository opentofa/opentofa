// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
)

// TestMain is also the guard that the tests start: it is this same program.
func TestMain(m *testing.M) {
	if does := os.Getenv(fakeKey); does != "" {
		if err := serveFake(does); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if dir := os.Getenv(lastingDir); dir != "" {
		guardsIn(dir)
	}
	if len(os.Args) == 3 && os.Args[1] == "--guard" {
		if err := Guard(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--guard" && os.Args[3] == "--restarted" {
		if err := Restarted(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// protect starts a guard that writes "before" in a file, and returns the file.
func protect(t *testing.T, seconds int, undo ...Request) (guard, path string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	root := t.TempDir()
	undo = append([]Request{{Operation: Write, Type: "file", Object: &resource.Object{
		Attributes: map[string]string{"path": "/motd", "mode": "0600"}, Content: []byte("before"),
	}}}, undo...)
	object, err := Execute(root, Request{Operation: Protect, Seconds: seconds, Undo: undo})
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(root, "motd")
	if err := os.WriteFile(path, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	return object.Attributes["guard"], path
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

func TestGuardKeepsAConfirmedChange(t *testing.T) {
	guard, path := protect(t, 1)
	if _, err := Execute("/", Request{Operation: Confirm, Key: guard}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	wantContent(t, path, "after")
	if left, err := os.ReadDir(filepath.Dir(guard)); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want nothing left", left, err)
	}
}

func TestGuardUndoesAChangeWithoutConfirmation(t *testing.T) {
	guard, path := protect(t, 1)
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(guardPause) {
		if left, err := os.ReadDir(filepath.Dir(guard)); err == nil && len(left) == 0 {
			break
		}
	}
	wantContent(t, path, "before")
	if _, err := Execute("/", Request{Operation: Confirm, Key: guard}); err == nil || !strings.Contains(err.Error(), "too late") {
		t.Errorf("got %v, want the confirmation to be too late", err)
	}
}

func TestGuardUndoesNow(t *testing.T) {
	guard, path := protect(t, 600)
	if _, err := Execute("/", Request{Operation: Undo, Key: guard}); err != nil {
		t.Fatal(err)
	}
	wantContent(t, path, "before")
	// What fails is reported, and does not stop the rest.
	guard, path = protect(t, 600, Request{Operation: Write, Type: "file"})
	if _, err := Execute("/", Request{Operation: Undo, Key: guard}); err == nil || !strings.Contains(err.Error(), "nothing to write") {
		t.Errorf("got %v, want the error of the guard", err)
	}
	wantContent(t, path, "before")
}

func TestGuardNames(t *testing.T) {
	for _, operation := range []Operation{Confirm, Undo} {
		for _, key := range []string{"/etc", "", filepath.Join(guards(), "other"), filepath.Join(guards(), guardPrefix+"1", "..", "x")} {
			if _, err := Execute("/", Request{Operation: operation, Key: key}); err == nil || !strings.Contains(err.Error(), "not a guard") {
				t.Errorf("%s %q: got %v, want a refusal", operation, key, err)
			}
		}
	}
}

// lastingDir is the variable that tells a guard which directories to use.
const lastingDir = "GUARD_TEST_DIR"

func guardsIn(dir string) {
	guardStore, guardUnits, guardMarks = filepath.Join(dir, "guards"), filepath.Join(dir, "units"), filepath.Join(dir, "marks")
}

// lasting makes the guards outlive a restart, in other directories.
func lasting(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	former, always := []string{guardStore, guardUnits, guardMarks}, outlives
	t.Cleanup(func() { guardStore, guardUnits, guardMarks, outlives = former[0], former[1], former[2], always })
	guardsIn(dir)
	t.Setenv(lastingDir, dir)
	outlives = func(string) bool { return true }
	for _, directory := range []string{guardUnits, guardMarks} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// stop ends a guard as a restart of the machine does.
func stop(t *testing.T, guard string) {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if text, err := os.ReadFile(file); err != nil || !strings.HasSuffix(string(text), "\x00--guard\x00"+guard+"\x00") {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if err != nil {
			t.Fatal(err)
		}
		process, err := os.FindProcess(pid)
		if err != nil {
			t.Fatal(err)
		}
		if err := process.Kill(); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("the guard does not run")
}

// restart runs what the unit of a guard runs.
func restart(t *testing.T, guard string) {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(guardUnits, "multi-user.target.wants", filepath.Base(guard)+".service"))
	if err != nil {
		t.Fatal(err)
	}
	_, command, _ := strings.Cut(string(text), "ExecStart=/bin/sh -c '")
	command, _, _ = strings.Cut(command, "'\n")
	if out, err := exec.Command("/bin/sh", "-c", command).CombinedOutput(); err != nil {
		t.Errorf("%s: %s", err, out)
	}
}

func wantNoGuard(t *testing.T) {
	t.Helper()
	for _, pattern := range []string{filepath.Join(guardStore, "*"), filepath.Join(guardUnits, "*.service"), filepath.Join(guardUnits, "*", "*"), filepath.Join(guardMarks, "*")} {
		if left, err := filepath.Glob(pattern); err != nil || len(left) > 0 {
			t.Errorf("still there: %v (%v)", left, err)
		}
	}
}

func TestGuardAfterARestart(t *testing.T) {
	tests := []struct{ name, suffix, want string }{
		{"not confirmed", "", "before"},
		{"while it was undone", undone, "before"},
		{"just after the confirmation", confirmed, "after"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lasting(t)
			guard, path := protect(t, 600)
			stop(t, guard)
			if tt.suffix != "" {
				if err := os.Rename(guard, guard+tt.suffix); err != nil {
					t.Fatal(err)
				}
			}
			restart(t, guard)
			wantContent(t, path, tt.want)
			wantNoGuard(t)
			// The command that asks once the machine is back has its answer.
			if _, err := Execute("/", Request{Operation: Confirm, Key: guard}); err == nil || !strings.Contains(err.Error(), "too late") {
				t.Errorf("got %v, want the confirmation to be too late", err)
			}
			if _, err := Execute("/", Request{Operation: Undo, Key: guard}); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestLastingGuardLeavesNothing(t *testing.T) {
	for _, operation := range []Operation{Confirm, Undo} {
		lasting(t)
		guard, path := protect(t, 600)
		if _, err := Execute("/", Request{Operation: operation, Key: guard}); err != nil {
			t.Fatal(err)
		}
		wantContent(t, path, map[Operation]string{Confirm: "after", Undo: "before"}[operation])
		wantNoGuard(t)
	}
}

func TestFailedGuardIsNotStartedAgain(t *testing.T) {
	lasting(t)
	guard, _ := protect(t, 1, Request{Operation: Write, Type: "file"})
	left := filepath.Join(guard+undone, guardError)
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(guardPause) {
		if _, err := os.Stat(left); err == nil {
			break
		}
	}
	// Only its error stays, for the command that asks for it.
	if files, err := os.ReadDir(filepath.Dir(left)); err != nil || len(files) != 1 {
		t.Errorf("got %v (%v), want the error only", files, err)
	}
	if units, err := filepath.Glob(filepath.Join(guardUnits, "*.service")); err != nil || len(units) > 0 {
		t.Errorf("got %v (%v), want no unit", units, err)
	}
	if _, err := Execute("/", Request{Operation: Undo, Key: guard}); err == nil || !strings.Contains(err.Error(), "nothing to write") {
		t.Errorf("got %v, want the error of the guard", err)
	}
}
