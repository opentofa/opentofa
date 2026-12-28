// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
)

// TestMain is also the guard that the tests start: it is this same program.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--guard" {
		if err := Guard(os.Args[2]); err != nil {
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
