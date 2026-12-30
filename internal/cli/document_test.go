// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestDocumentInAFile checks that -json-into writes what -json does, beside the text.
func TestDocumentInAFile(t *testing.T) {
	dir, _ := managed(t)
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, string(text)+"output \"path\" { value = file.motd.path }\n")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	saved := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out="+saved)
	times := regexp.MustCompile(`"made_at": "[^"]*"`)
	for _, args := range [][]string{
		{"output"}, {"output", "path"}, {"show"}, {"show", "-state"}, {"show", saved}, {"show", "-plan=" + saved},
		{"state", "show", "file.motd"}, {"validate"}, {"plan"}, {"plan", "-destroy"},
	} {
		args = append([]string{"-chdir=" + dir}, args...)
		file := filepath.Join(t.TempDir(), "json")
		want, _ := run(t, ExitOK, "", args...)
		if got, _ := run(t, ExitOK, "", append(args, "-json-into="+file)...); got != want {
			t.Errorf("%v: got %q beside the file, want %q", args, got, want)
		}
		document, _ := run(t, ExitOK, "", append(args, "-json")...)
		written, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := times.ReplaceAllString(string(written), ""), times.ReplaceAllString(document, ""); got != want {
			t.Errorf("%v: got %q in the file, want %q", args, got, want)
		}
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%v: got %v and %v, want a file that only its user reads", args, info, err)
		}
		run(t, ExitError, "", append(args, "-json", "-json-into="+file)...)
	}
	run(t, ExitError, "", "-chdir="+dir, "output", "-raw", "-json-into="+saved+"x", "path")
}

func TestShowOptions(t *testing.T) {
	dir, _ := managed(t)
	saved := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out="+saved)
	want, _ := run(t, ExitOK, "", "-chdir="+dir, "docs", "-json")
	for _, args := range [][]string{{"-chdir=" + dir, "show", "-json", "-config"}, {"show", "-json", "-module=" + dir}} {
		if got, _ := run(t, ExitOK, "", args...); len(got) < 100 || args[0] != "show" && got != want {
			t.Errorf("%v: got %q, want %q", args, got, want)
		}
	}
	for _, args := range [][]string{{"-config"}, {"-module=."}, {"-state", "-plan=" + saved}, {"-plan=" + saved, saved}, {"-json", "-config", saved}, {"-plan=" + dir}} {
		run(t, ExitError, "", append([]string{"-chdir=" + dir, "show"}, args...)...)
	}
}

// TestValidateChecksTheTests checks the files of the tests with the configuration.
func TestValidateChecksTheTests(t *testing.T) {
	dir, _ := managed(t)
	write := func(name, text string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(t, ExitOK, "", "-chdir="+dir, "validate")
	run(t, ExitError, "", "-chdir="+dir, "validate", "-test-directory=checks")
	write("checks/a.hcl", "run \"a\" {\n  assert { condition = true }\n}\n")
	run(t, ExitOK, "", "-chdir="+dir, "validate", "-test-directory=checks")
	write("tests/a.hcl", "run \"a\" {\n  assert { conditions = true }\n}\n")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "validate")
	wantContains(t, stderr, "a.hcl line 2")
	wantContains(t, stderr, "assert { conditions = true }")
	stdout, _ := run(t, ExitError, "", "-chdir="+dir, "validate", "-json")
	wantContains(t, stdout, `"error_count": `)
	run(t, ExitOK, "", "-chdir="+dir, "validate", "-no-tests")
	run(t, ExitOK, "", "-chdir="+dir, "validate", "-test-directory=checks")
	run(t, ExitOK, "", "-chdir="+dir, "test", "-test-directory=checks")
}
