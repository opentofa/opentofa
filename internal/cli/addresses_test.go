// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func wantAll(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, one := range want {
		wantContains(t, got, one)
	}
}

func TestReplaceOption(t *testing.T) {
	dir, files := several(t, "")
	one := `file.many["a"]`
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-replace", one, "-replace", "test_thing.a", "-replace", one)
	wantAll(t, stdout, "as -replace asks", "Plan: 2 to replace.")
	// The plan leaves nothing in the state.
	stdout, _ = run(t, ExitError, "no\n", "-chdir="+dir, "apply", "-replace", one)
	wantContains(t, stdout, "Nothing was changed.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-replace", one)
	wantAll(t, stdout, one+": replace done\n", "Changes applied: 1.")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1")
	wantContains(t, stdout, "asked to replace "+one)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1", "-json")
	wantContains(t, words(stdout), `"replace": [ "file.many[\"a\"]" ]`)

	file := filepath.Join(files, "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", file, "-replace", "test_thing.a")
	_, stderr := run(t, ExitUsage, "", "-chdir="+dir, "apply", "-replace", one, file)
	wantContains(t, stderr, "a saved plan already tells what it replaces")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", file)
	wantContains(t, stdout, "test_thing.a: replace done\nChanges applied: 1.")
}

func TestReplaceOptionIsRefused(t *testing.T) {
	dir, _ := several(t, "")
	for _, tt := range []struct {
		code int
		want string
		args []string
	}{
		{ExitUsage, "is a module", []string{"plan", "-replace", "module.m"}},
		{ExitUsage, "is not the address", []string{"apply", "-replace", "file"}},
		{ExitUsage, "-replace does not go with -destroy", []string{"plan", "-destroy", "-replace", "test_thing.a"}},
		{ExitUsage, "-replace does not go with it", []string{"apply", "-refresh-only", "-replace", "test_thing.a"}},
		{ExitUsage, "flag provided but not defined", []string{"destroy", "-replace", "test_thing.a"}},
		{ExitError, "there is no test_thing.b", []string{"apply", "-auto-approve", "-replace", "test_thing.b"}},
	} {
		_, stderr := run(t, tt.code, "", append([]string{"-chdir=" + dir}, tt.args...)...)
		wantContains(t, words(stderr), tt.want)
	}
}

func TestReplaceInAStack(t *testing.T) {
	newOffline(t)
	files := t.TempDir()
	unit := "host \"me\" { connection = \"local\" }\nresource \"file\" \"a\" {\n  host = host.me\n  path = \"" + files + "/NAME\"\n  content = \"x\"\n}\n"
	live := stackOf(t, map[string]string{"one": strings.ReplaceAll(unit, "NAME", "one"), "two": strings.ReplaceAll(unit, "NAME", "two")}, nil)
	rewrite(t, live, "unit \"one\" { source = \"../one\" }\nunit \"two\" { source = \"../two\" }\n")
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	for _, args := range [][]string{{"plan"}, {"apply", "-auto-approve"}, {"plan", "-json"}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + live}, append(args, "-replace", "file.a")...)...)
		wantContains(t, stderr, "-replace needs -unit")
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve", "-replace", "file.a", "-unit", "two")
	wantContains(t, stdout, "file.a: replace done\nChanges applied: 1.")
}
