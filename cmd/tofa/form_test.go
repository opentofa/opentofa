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
)

// TestStateInClear has a user without any key, whose state is in clear.
func TestStateInClear(t *testing.T) {
	bin := build(t)
	home, dir := t.TempDir(), t.TempDir()
	path := filepath.Join(t.TempDir(), "a")
	text := fmt.Sprintf(`state "local" { encrypted = false }
host "me" { connection = "local" }
variable "password" {
  type      = string
  sensitive = true
}
resource "file" "a" {
  host    = host.me
  path    = %q
  content = var.password
}
output "password" {
  value     = var.password
  sensitive = true
}
`, path)
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"apply", "-auto-approve"}, {"plan"}, {"show", "-json"}, {"plan", "-out", "web.plan"}, {"apply", "web.plan"}} {
		command := exec.Command(bin, append([]string{"-chdir=" + dir}, args...)...)
		command.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TOFA_VAR_password=hunter2"}
		out, err := command.CombinedOutput()
		if err != nil || strings.Contains(string(out), "hunter2") {
			t.Errorf("%v: %v: %s, want no error and no secret", args, err, out)
		}
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) > 0 {
		t.Errorf("got %v (%v), want no key", entries, err)
	}
	text, saved := "", filepath.Join(dir, ".tofa", "state.json")
	if content, err := os.ReadFile(saved); err == nil {
		text = string(content)
	}
	if !strings.Contains(text, "\"value\": \"hunter2\"") {
		t.Errorf("got %q in %s, want the value", text, saved)
	}
}
