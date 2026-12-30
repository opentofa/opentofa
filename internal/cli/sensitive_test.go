// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestShowSensitive checks that a sensitive value is in no output, unless it is asked for.
func TestShowSensitive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	dir := configure(t, "variable \"key\" { sensitive = true }\nhost \"me\" { connection = \"local\" }\n"+
		"resource \"file\" \"key\" {\n  host = host.me\n  path = \""+path+"\"\n  content = var.key\n}\n"+
		"output \"key\" {\n  value = var.key\n  sensitive = true\n}\n")
	saved := filepath.Join(t.TempDir(), "plan")
	t.Setenv("TOFA_VAR_key", "s3cret")
	for _, tt := range []struct {
		input string
		args  []string
	}{
		{"", []string{"plan", "-out=" + saved}},
		{"", []string{"apply", "-auto-approve"}},
		{"", []string{"output"}},
		{"", []string{"show"}},
		{"", []string{"show", "-json"}},
		{"var.key", []string{"console"}},
	} {
		if tt.args[0] == "apply" {
			// The file of the plan never has them.
			stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "plan", "-show-sensitive", "-out="+saved)
			wantContains(t, stdout, "s3cret")
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "show", saved)
			if strings.Contains(stdout+stderr, "s3cret") {
				t.Errorf("the saved plan shows the value:\n%s", stdout)
			}
			run(t, ExitError, "", "-chdir="+dir, "show", "-show-sensitive", saved)
		}
		args := append([]string{"-chdir=" + dir}, tt.args...)
		stdout, stderr := run(t, ExitOK, tt.input, args...)
		if strings.Contains(stdout+stderr, "s3cret") {
			t.Errorf("%v shows the value:\n%s%s", tt.args, stdout, stderr)
		}
		if tt.args[0] == "apply" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		stdout, _ = run(t, ExitOK, tt.input, append(args, "-show-sensitive")...)
		if !strings.Contains(stdout, "s3cret") {
			t.Errorf("%v -show-sensitive does not show the value:\n%s", tt.args, stdout)
		}
	}
}
