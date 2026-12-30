// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// terminal opens a pseudo-terminal: what is written to the second file is read
// from the first one.
func terminal(t *testing.T) (reader, writer *os.File) {
	t.Helper()
	reader, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	var number, unlock uint32
	for request, value := range map[uintptr]*uint32{syscall.TIOCSPTLCK: &unlock, syscall.TIOCGPTN: &number} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, reader.Fd(), request, uintptr(unsafe.Pointer(value))); errno != 0 {
			t.Fatal(errno)
		}
	}
	writer, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return reader, writer
}

// TestColors runs the command in a terminal, or with one of its outputs only.
func TestColors(t *testing.T) {
	bin := build(t)
	dir := t.TempDir()
	text := "host \"me\" { connection = \"local\" }\nresource \"file\" \"a\" {\n  host = host.me\n  path = \"/nonexistent/a\"\n  content = \"a\"\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		args        []string
		environment string
		// onlyOut and onlyErr tell which output is the terminal, both without them.
		onlyOut, onlyErr bool
		colored          bool
	}{
		"terminal":                    {args: []string{"validate", dir}, colored: true},
		"option":                      {args: []string{"validate", "-no-color", dir}},
		"option before the command":   {args: []string{"-no-color", "validate", dir}},
		"NO_COLOR":                    {args: []string{"validate", dir}, environment: "NO_COLOR=1"},
		"empty NO_COLOR":              {args: []string{"validate", dir}, environment: "NO_COLOR=", colored: true},
		"dumb terminal":               {args: []string{"validate", dir}, environment: "TERM=dumb"},
		"result in a terminal":        {args: []string{"validate", dir}, onlyOut: true, colored: true},
		"errors elsewhere":            {args: []string{"unknown"}, onlyOut: true},
		"errors in a terminal":        {args: []string{"unknown"}, onlyErr: true, colored: true},
		"result elsewhere":            {args: []string{"validate", dir}, onlyErr: true},
		"mistake with an option":      {args: []string{"validate", "-unknown", "-no-color"}},
		"documentation in a terminal": {args: []string{"-chdir=" + dir, "docs"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			reader, writer := terminal(t)
			var other strings.Builder
			command := exec.Command(bin, tt.args...)
			command.Env = append(os.Environ(), "TERM=xterm", "NO_COLOR=", tt.environment)
			command.Stdout, command.Stderr = writer, writer
			if tt.onlyOut {
				command.Stderr = &other
			}
			if tt.onlyErr {
				command.Stdout = &other
			}
			err := command.Start()
			_ = writer.Close()
			if err != nil {
				t.Fatal(err)
			}
			// The end of a pseudo-terminal is an error.
			shown, err := io.ReadAll(reader)
			if err != nil && !errors.Is(err, syscall.EIO) {
				t.Error(err)
			}
			_ = command.Wait()
			if got := strings.Contains(string(shown), "\x1b["); got != tt.colored {
				t.Errorf("got %q, want colors: %t", shown, tt.colored)
			}
			if strings.Contains(other.String(), "\x1b") {
				t.Errorf("got %q out of the terminal, want no color", other.String())
			}
			if len(shown)+other.Len() == 0 {
				t.Error("got nothing")
			}
		})
	}
}
