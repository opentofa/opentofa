// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"testing"

	"github.com/opentofa/opentofa/internal/version"
)

// decoded reads the only JSON value of a text, which starts with its format.
func decoded[T any](t *testing.T, text string) T {
	t.Helper()
	var header struct {
		Format  int
		Version string `json:"tofa_version"`
	}
	var value T
	for _, to := range []any{&header, &value} {
		if err := json.Unmarshal([]byte(text), to); err != nil {
			t.Fatalf("%v in %s", err, text)
		}
	}
	if header.Format != 1 || header.Version != version.Version {
		t.Errorf("got the format %d of tofa %q", header.Format, header.Version)
	}
	return value
}

func TestDocsAsJSON(t *testing.T) {
	dir := configure(t, "")
	rewrite(t, dir, `# A module.

variable "password" {
  default   = "hunter2"
  sensitive = true
}
resource "file" "a" {
  host    = host.missing
  content = var.password
}
`)
	stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "docs", "-json")
	got := decoded[struct {
		Description string
		Resources   map[string]struct {
			Arguments map[string]struct{ References []string }
		}
	}](t, stdout)
	references := got.Resources["file.a"].Arguments["content"].References
	if got.Description != "A module." || len(references) != 1 || references[0] != "var.password" || stderr != "" {
		t.Errorf("got %+v and %q", got, stderr)
	}
	wantNo(t, stdout, "hunter2")

	run(t, ExitUsage, "", "-chdir="+dir, "docs", "-json", "-write")
	run(t, ExitUsage, "", "-chdir="+dir, "docs", "-json", "-check")
	rewrite(t, dir, "variable {}\n")
	stdout, stderr = run(t, ExitError, "", "-chdir="+dir, "docs", "-json")
	if stdout != "" {
		t.Errorf("got %q on stdout, want nothing", stdout)
	}
	wantContains(t, stderr, "main.hcl line 1")
}
