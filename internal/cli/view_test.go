// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// TestViewOfTheDiagnostics checks what the options of the command line show of the errors and
// of the warnings.
func TestViewOfTheDiagnostics(t *testing.T) {
	warning := func(detail string) *hcl.Diagnostic {
		return &hcl.Diagnostic{Severity: hcl.DiagWarning, Summary: "Odd", Detail: detail}
	}
	mistake := func(detail string) *hcl.Diagnostic {
		return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Wrong", Detail: detail}
	}
	warnings := hcl.Diagnostics{warning("one"), warning("two"), warning("three")}
	for line, tt := range map[string]struct {
		diags     hcl.Diagnostics
		want, not []string
	}{
		"":                            {warnings, []string{"one", "(2 other warnings with this summary"}, []string{"two", "three"}},
		"-consolidate-warnings=false": {warnings, []string{"one", "two", "three"}, []string{"other warnings"}},
		"-compact-warnings":           {warnings, []string{"Warnings:\n- Odd\nTo see"}, []string{"one"}},
		"-compact-warnings -concise":  {hcl.Diagnostics{warning("one"), mistake("two")}, []string{"one", "two"}, nil},
		"-consolidate-warnings":       {hcl.Diagnostics{mistake("one"), mistake("two")}, []string{"one", "two"}, []string{"other errors"}},
		"-consolidate-errors":         {hcl.Diagnostics{mistake("one"), mistake("two")}, []string{"one", "(1 other errors with this summary"}, []string{"two"}},
		"-deprecation=module:none":    {warnings[:1], []string{"one"}, []string{"other"}},
	} {
		var stderr strings.Builder
		output := screen{Writer: &stderr, view: &view{eachError: true}}
		if code, ok := parse(newFlags("plan"), strings.Fields(line), output); !ok {
			t.Fatalf("%s: got %d and %q", line, code, stderr.String())
		}
		want := ExitOK
		if tt.diags.HasErrors() {
			want = ExitError
		}
		if code := report(output, &config.Config{}, tt.diags); code != want {
			t.Errorf("%s: got the exit code %d, want %d", line, code, want)
		}
		for _, text := range tt.want {
			wantContains(t, stderr.String(), text)
		}
		for _, text := range tt.not {
			wantNo(t, stderr.String(), text)
		}
	}
	_, stderr := run(t, ExitError, "", "plan", "-deprecation=module:some")
	wantContains(t, stderr, "it is module:all, module:local or module:none")
}

func TestConcise(t *testing.T) {
	dir, _ := managed(t)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-concise")
	wantContains(t, stdout, "file.motd on me: create")
	wantContains(t, stdout, "Changes applied: 1.")
	wantNo(t, stdout, "create done")
}
