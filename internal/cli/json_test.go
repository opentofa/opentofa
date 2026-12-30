// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"path/filepath"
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

// TestPlanAsJSON reads the plan on the output, without any message.
func TestPlanAsJSON(t *testing.T) {
	ownKey(t)
	dir := configure(t, secretly(t))
	type described struct {
		Changes   []struct{ Address, Action string }
		Variables map[string]struct {
			Value     any
			Sensitive bool
		}
		Configuration struct{ Resources map[string]any }
	}
	planFile := filepath.Join(t.TempDir(), "plan")
	stdout, stderr := run(t, ExitOK, "", "-chdir="+dir, "plan", "-json", "-out", planFile)
	got := decoded[described](t, stdout)
	if len(got.Changes) != 1 || got.Changes[0].Address != "file.a" || got.Changes[0].Action != "create" || !got.Variables["password"].Sensitive || len(got.Configuration.Resources) != 1 {
		t.Errorf("got %+v", got)
	}
	wantContains(t, stderr, "The plan is saved, encrypted.")
	if shown, _ := run(t, ExitOK, "", "show", "-json", planFile); shown != stdout {
		t.Errorf("got %s, want the plan as it was shown, %s", shown, stdout)
	}
	wantNo(t, stdout+stderr, "hunter2")

	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "plan", "-json")
	if got := decoded[described](t, stdout); len(got.Changes) != 0 || stderr != "" {
		t.Errorf("got %+v and %q, want no change", got, stderr)
	}

	stdout, _ = run(t, ExitError, "", "-chdir="+dir, "plan", "-json", "-out", filepath.Join(dir, "main.hcl"))
	if stdout != "" {
		t.Errorf("got %q on the output, want nothing", stdout)
	}
	rewrite(t, dir, "locals { a = local.b }\n")
	stdout, stderr = run(t, ExitError, "", "-chdir="+dir, "plan", "-json")
	if stdout != "" {
		t.Errorf("got %q on the output, want nothing", stdout)
	}
	wantContains(t, stderr, "local.b")
}

func TestPlanOfAUnitAsJSON(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	dir := filepath.Join(parent, "prod")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-json", "-unit", "network")
	wantContains(t, stdout, `"changes":[{"address":"file.a"`)
	if !json.Valid([]byte(stdout)) {
		t.Errorf("got %s, want JSON", stdout)
	}
}

// TestShowPlanOfAnotherBuild shows plans as other builds save them.
func TestShowPlanOfAnotherBuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan")
	former := `{"format":1,"made_at":"2026-01-02T03:04:05Z","changes":[],"outputs":{}}`
	overwrite(t, path, `{"kind":"tofa plan","format":1,"text":"No changes.\n","json":`+former+`}`)
	if stdout, _ := run(t, ExitOK, "", "show", "-json", path); stdout != former+"\n" {
		t.Errorf("got %q, want the JSON as it was saved, %q", stdout, former)
	}
	overwrite(t, path, `{"kind":"tofa plan","format":2}`)
	stdout, stderr := run(t, ExitError, "", "show", "-json", path)
	if stdout != "" {
		t.Errorf("got %q on the output, want nothing", stdout)
	}
	wantContains(t, stderr, "has the format 2 and this version reads the format 1")
}
