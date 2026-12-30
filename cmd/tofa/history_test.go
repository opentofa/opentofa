// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHistoryOfAKilledApply kills an apply in the middle of its changes: the history tells
// what it was doing, and the next command goes on.
func TestHistoryOfAKilledApply(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
	started := filepath.Join(dir, "started")
	text := fmt.Sprintf(`host "me" { connection = "local" }
resource "file" "a" {
  host    = host.me
  path    = "%[1]s/a"
  content = "a"
}
action "command" "wait" {
  host         = host.me
  command      = "echo $$ >%[1]s/new && mv %[1]s/new %[1]s/started && exec sleep 60"
  triggered_by = [file.a]
}
`, dir)
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := build(t)
	command := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			t.Fatal("the action was not started")
		}
	}
	history := func(want ...string) {
		t.Helper()
		out, err := exec.Command(bin, "-chdir="+dir, "history").CombinedOutput()
		for _, one := range want {
			if err != nil || !strings.Contains(string(out), one) {
				t.Errorf("got %v and %s, want %q", err, out, one)
			}
		}
	}
	history("apply: not ended", "action.command.wait on me: run, not known whether it is done")
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	if pid, err := os.ReadFile(started); err == nil {
		_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
	}
	history("apply: not ended")
	if out, err := exec.Command(bin, "-chdir="+dir, "destroy", "-auto-approve").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	history("destroy: done", "apply: stopped before its end")
}
