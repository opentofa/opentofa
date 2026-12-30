// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/resource"
)

// TestNothingIsManagedOnALiveSystem has every operation refused before it does anything.
func TestNothingIsManagedOnALiveSystem(t *testing.T) {
	refused := errors.New("the machine runs the live system")
	check := checkLasting
	t.Cleanup(func() { checkLasting = check })
	checkLasting = func(string, any) error { return refused }
	root := t.TempDir()
	path := filepath.Join(root, "motd")
	if err := os.WriteFile(path, []byte("live\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := resource.File{}.Object(map[string]string{"path": "/motd", "content": "new\n"})
	for _, operation := range []Operation{Read, Write, Delete, Prune} {
		if _, err := Execute(root, Request{Operation: operation, Type: "file", Key: "/motd", Object: file}); !errors.Is(err, refused) {
			t.Errorf("%s: got %v, want an error", operation, err)
		}
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "live\n" {
		t.Errorf("got %q (%v), want the file as it was", content, err)
	}
	action := &resource.Object{Attributes: map[string]string{"command": "true"}}
	if _, err := Execute("/", Request{Operation: Run, Type: "command", Object: action}); !errors.Is(err, refused) {
		t.Errorf("got %v, want an error for an action", err)
	}
	if _, err := Execute(root, Request{Operation: Restart, Type: "file"}); err == nil {
		t.Error("a file restarts a machine")
	}
}
