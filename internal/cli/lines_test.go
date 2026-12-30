// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// linesOf reads lines of JSON, which must start with the version.
func linesOf(t *testing.T, text string) []map[string]any {
	t.Helper()
	var list []map[string]any
	for line := range strings.Lines(text) {
		one := map[string]any{}
		if err := json.Unmarshal([]byte(line), &one); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if one["@message"] == "" || one["@level"] == "" || one["@timestamp"] == "" || one["@module"] != "tofa.ui" {
			t.Errorf("got %v, want a message, a level, a time and a module", one)
		}
		list = append(list, one)
	}
	if len(list) == 0 || list[0]["type"] != lineVersion {
		t.Fatalf("got %q, want the version first", text)
	}
	return list
}

func kindsOf(list []map[string]any) (kinds []string) {
	for _, one := range list {
		if kind, ok := one["type"].(string); ok {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func TestLinesOfApply(t *testing.T) {
	dir, path := managed(t)
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, string(text)+"output \"shown\" { value = \"a\" }\noutput \"secret\" {\n  value = \"hunter2\"\n  sensitive = true\n}\n")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-json")
	if stderr != "" || !slices.Equal(kindsOf(linesOf(t, stdout)), []string{lineVersion, lineDiagnostic}) {
		t.Errorf("got %q and %q, want an error alone", stdout, stderr)
	}
	wantContains(t, stdout, "needs -auto-approve, or a saved plan")
	wantAbsent(t, path)

	stdout, stderr = run(t, ExitOK, "", "-chdir="+dir, "apply", "-json", "-auto-approve")
	want := []string{lineVersion, linePlanned, linePlanned, linePlanned, lineSummary, lineApplied, lineSummary, lineOutputs}
	list := linesOf(t, stdout)
	if got := kindsOf(list); stderr != "" || !slices.Equal(got, want) {
		t.Errorf("got %q and %q, want %q", got, stderr, want)
	}
	wantNo(t, stdout, "hunter2")
	wantContains(t, stdout, `"operation":"apply"`)
	wantContains(t, stdout, `"secret":{"sensitive":true}`)

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "list", "-json")
	if list := linesOf(t, stdout); list[1]["@message"] != "file.motd" || list[1]["type"] != lineAddress {
		t.Errorf("got %q", stdout)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "workspace", "list", "-json")
	wantContains(t, stdout, `"current_workspace":"default"`)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "-json", "file.motd")
	wantContains(t, stdout, `"@message":"file.motd: forgotten`)
}

// TestLinesInAFile checks that -json-into changes nothing of what is shown.
func TestLinesInAFile(t *testing.T) {
	dir, _ := managed(t)
	file := filepath.Join(t.TempDir(), "lines")
	stdout, _ := runInColor(t, ExitOK, "yes\n", "-chdir="+dir, "apply", "-json-into="+file)
	wantContains(t, stdout, "file.motd: "+green+"create done")
	wantNo(t, stdout, "@message")
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	wantPlain(t, string(text))
	if got := kindsOf(linesOf(t, string(text))); !slices.Contains(got, lineApplied) {
		t.Errorf("got %q", got)
	}
	overwrite(t, filepath.Join(dir, "main.hcl"), "resource {\n")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "destroy", "-auto-approve", "-json", "-json-into="+file)
	if text, err = os.ReadFile(file); err != nil || string(text) != stdout || stderr != "" {
		t.Errorf("got %q in the file (%v), %q and %q", text, err, stdout, stderr)
	}
	wantContains(t, stdout, `"range":{"filename":"main.hcl"`)
	run(t, ExitError, "", "-chdir="+dir, "init", "-json-into="+filepath.Join(dir, "none", "lines"))
}

func TestLinesOfAStack(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	stdout, _ := run(t, ExitOK, "", "-chdir="+filepath.Join(parent, "prod"), "apply", "-json", "-auto-approve")
	units := map[any]int{}
	for _, one := range linesOf(t, stdout) {
		if one["type"] == lineApplied {
			units[one["unit"]]++
		}
	}
	if len(units) != 2 || units["web"] != 1 || units["network"] != 1 {
		t.Errorf("got the changes of %v in %s", units, stdout)
	}
	wantNo(t, stdout, "== unit")
}
