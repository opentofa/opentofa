// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	t.Run("validate", func(t *testing.T) {
		dir := t.TempDir()
		text := "resource \"file\" \"motd\" {\n  host = host.web1\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, "validate", dir).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("got %v, want the exit code 1", err)
		}
		if !strings.Contains(string(out), "main.hcl line 2") {
			t.Errorf("got %q, want the position of the error", out)
		}
	})

	t.Run("configuration of the lab", func(t *testing.T) {
		if out, err := exec.Command(bin, "validate", filepath.Join("..", "..", "lab", "config")).CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, out)
		}
	})

	t.Run("tests of the modules", func(t *testing.T) {
		modules, err := filepath.Glob(filepath.Join("..", "..", "examples", "modules", "*"))
		if err != nil || len(modules) == 0 {
			t.Fatalf("got %v and %v, want modules", modules, err)
		}
		for _, module := range modules {
			if out, err := exec.Command(bin, "-chdir="+module, "test").CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", module, err, out)
			}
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
