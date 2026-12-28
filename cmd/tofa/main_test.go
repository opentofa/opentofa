// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/version"
)

// build compiles the command and returns the path of the binary.
func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tofa")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestCommand(t *testing.T) {
	bin := build(t)

	t.Run("version", func(t *testing.T) {
		out, err := exec.Command(bin, "-version").Output()
		if err != nil {
			t.Fatal(err)
		}
		if want := "tofa " + version.Version + "\n"; string(out) != want {
			t.Errorf("stdout: got %q, want %q", out, want)
		}
	})

	t.Run("usage error", func(t *testing.T) {
		err := exec.Command(bin, "-unknown").Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("got %v, want an exit error", err)
		}
		if exit.ExitCode() != 2 {
			t.Errorf("exit code: got %d, want 2", exit.ExitCode())
		}
	})
}
