// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutoApprove(t *testing.T) {
	dir, path := managed(t)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	wantNo(t, stdout, "Type yes")
	wantText(t, path, "hello\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantNo(t, stdout, "Type yes")
	wantAbsent(t, path)

	ran := filepath.Join(t.TempDir(), "ran")
	dir = configure(t, fmt.Sprintf("host \"me\" { connection = \"local\" }\naction \"command\" \"touch\" {\n  host = host.me\n  command = \"echo done > %s\"\n}\n", ran))
	run(t, ExitError, "", "-chdir="+dir, "run", "action.command.touch", "-auto-approve=false")
	wantAbsent(t, ran)
	run(t, ExitOK, "", "-chdir="+dir, "run", "action.command.touch", "-auto-approve")
	wantText(t, ran, "done\n")
}

func TestAutoApproveOfAStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	wantNo(t, stdout, "Type yes")
	wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")
	run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve", "-unit", "web")
	wantAbsent(t, files+"/prod/web")
	wantText(t, files+"/prod/network", "prod")
	run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve")
	wantAbsent(t, files+"/prod/network")
}

// TestAutoApproveOnlyAnswersTheQuestion checks that what is refused stays so.
func TestAutoApproveOnlyAnswersTheQuestion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a")
	text := fmt.Sprintf("host \"me\" { connection = \"local\" }\nresource \"file\" \"a\" {\n  host = host.me\n  path = %q\n  content = \"a\"\n  lifecycle { prevent_destroy = true }\n}\n", path)
	dir := configure(t, text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stderr, "prevent_destroy")
	wantText(t, path, "a")

	planFile := filepath.Join(t.TempDir(), "plan")
	rewrite(t, dir, strings.Replace(text, `"a"
  lifecycle`, `"b"
  lifecycle`, 1))
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	overwrite(t, path, "found")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", planFile)
	wantContains(t, stderr, "file.a")
	wantText(t, path, "found")

	// What asks nothing has no such option.
	run(t, ExitUsage, "", "-chdir="+dir, "plan", "-auto-approve")
	run(t, ExitUsage, "", "-chdir="+dir, "import", "random_uuid.a", "id", "-auto-approve")
}
