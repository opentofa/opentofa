// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/version"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"version", []string{"-version"}, ExitOK, "tofa " + version.Version + "\n", ""},
		{"help", []string{"-help"}, ExitOK, overview(), ""},
		{"no argument", nil, ExitUsage, "", "an option is required"},
		{"unknown option", []string{"-unknown"}, ExitUsage, "", "-unknown"},
		{"unexpected argument", []string{"extra"}, ExitUsage, "", `unexpected argument "extra"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runFrom(t, tt.args, strings.NewReader(""), &stdout, &stderr); code != tt.code {
				t.Errorf("exit code: got %d, want %d", code, tt.code)
			}
			if stdout.String() != tt.stdout {
				t.Errorf("stdout: got %q, want %q", stdout.String(), tt.stdout)
			}
			if tt.stderr == "" && stderr.Len() > 0 {
				t.Errorf("stderr: got %q, want nothing", stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr: got %q, want %q in it", stderr.String(), tt.stderr)
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken") }

func TestRunReportsFailedWrite(t *testing.T) {
	if code := Run([]string{"-version"}, strings.NewReader(""), brokenWriter{}, &bytes.Buffer{}); code != ExitError {
		t.Errorf("exit code: got %d, want %d", code, ExitError)
	}
}

func helpOf(name string) string {
	var found *command
	_ = newFlags("test").parse(strings.Fields(name), branches(commands(), func(one *command, _ []string) { found = one })...)
	return found.help()
}
