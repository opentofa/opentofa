// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/registry"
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
		{"version", []string{"-version"}, ExitOK, "tofa " + version.Version + "\non " + registry.ThisPlatform.String() + "\n", ""},
		{"help", []string{"-help"}, ExitOK, overview(), ""},
		{"no argument", nil, ExitError, overview(), ""},
		{"unknown option", []string{"-unknown"}, ExitError, "", "-unknown"},
		{"unexpected argument", []string{"extra"}, ExitError, "", `there is no command named "extra".`},
		{"mistyped", []string{"plna"}, ExitError, "", `Did you mean "plan"?`},
		{"no subcommand", []string{"state"}, 127, helpOf("state"), ""},
		{"no workspace subcommand", []string{"workspace"}, ExitError, helpOf("workspace"), ""},
		{"mistyped subcommand", []string{"state", "lsit"}, 127, "", `Did you mean "list"?`},
		{"help of a subcommand", []string{"-help", "state", "list"}, ExitOK, helpOf("state list"), ""},
		{"help before the subcommand", []string{"state", "-help", "list"}, ExitOK, helpOf("state list"), ""},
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
	found, _ := findIn(commands(), strings.Fields(name))
	return found.help()
}

func TestChdir(t *testing.T) {
	dir, path := managed(t)
	parent := filepath.Dir(dir)
	t.Chdir(parent)
	run(t, ExitOK, "", "-chdir", filepath.Base(dir), "apply", "-auto-approve")
	wantText(t, path, "hello\n")
	if _, err := os.Stat(filepath.Join(dir, ".tofa")); err != nil {
		t.Errorf("got %v, want the state next to the configuration", err)
	}

	// The argument starts from the directory of the option.
	t.Chdir(filepath.Dir(parent))
	stdout, _ := run(t, ExitOK, "", "-chdir="+filepath.Base(parent), "fmt", filepath.Base(dir))
	wantContains(t, stdout, filepath.Join(filepath.Base(dir), "main.hcl"))

	_, stderr := run(t, ExitError, "", "-chdir", filepath.Join(dir, "absent"), "plan")
	wantContains(t, stderr, "absent: no such file")
}
