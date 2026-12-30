// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "done")
	if err := (Command{}).Run(map[string]string{"command": "echo a | cat >" + path}); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "a\n" {
		t.Errorf("got %q (%v)", content, err)
	}
	if err := (Command{}).Run(map[string]string{"command": "echo why >&2; exit 3"}); err == nil || !strings.Contains(err.Error(), "why") {
		t.Errorf("got %v, want the message of the command", err)
	}
}

func TestServiceActions(t *testing.T) {
	dir := fakeCommands(t, map[string]string{"systemctl": "echo \"$*\" >>\"$FAKE/log\"\n"})
	for _, name := range []string{"service_reload", "service_restart"} {
		action, ok := LookupAction(name)
		if !ok {
			t.Fatalf("there is no action %s", name)
		}
		if err := action.Run(map[string]string{"name": "web"}); err != nil {
			t.Error(err)
		}
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if want := "daemon-reload\nreload -- web\ndaemon-reload\nrestart -- web\n"; err != nil || string(log) != want {
		t.Errorf("got %q (%v), want %q", log, err, want)
	}
}
