// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParallelismValues(t *testing.T) {
	dir, path := managed(t)
	for _, value := range []string{"0", "-1", "two", "1.5", ""} {
		for _, command := range []string{"plan", "apply", "destroy"} {
			_, stderr := run(t, ExitUsage, "", "-chdir="+dir, command, "-parallelism", value)
			wantContains(t, stderr, "the number of operations at the same time is 1 or more")
		}
	}
	run(t, ExitUsage, "", "validate", "-parallelism", "1", dir)

	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-parallelism", "1", "-wave", "1")
	wantContains(t, stdout, "file.motd: create done")
	overwrite(t, path, "drift")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-parallelism", "1", "-out", planFile)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-parallelism", "1", planFile)
	wantText(t, path, "hello\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-parallelism", "1")
	wantContains(t, stdout, "file.motd: delete done")
}

// TestParallelismOfTheConnections has an ssh that tells when it starts and ends,
// and reaches nothing.
func TestParallelismOfTheConnections(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho start >>'"+log+"'\nsleep 0.05\necho end >>'"+log+"'\nexit 255\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := configure(t, `host "web" {
  count   = 5
  address = "10.0.0.${count.index}"
}
resource "file" "a" {
  count   = 5
  host    = host.web[count.index]
  path    = "/a"
  content = ""
}
`)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan", "-parallelism", "1")
	if strings.Count(stderr, "Unreachable host") != 5 {
		t.Errorf("got %q", stderr)
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != strings.Repeat("start\nend\n", 5) {
		t.Errorf("got %v and the connections %q, want one at a time", err, got)
	}
}
