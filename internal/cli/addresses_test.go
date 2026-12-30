// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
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
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-replace", one, file)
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
		{ExitError, "is a module", []string{"plan", "-replace", "module.m"}},
		{ExitError, "is not the address", []string{"apply", "-replace", "file"}},
		{ExitError, "-replace does not go with -destroy", []string{"plan", "-destroy", "-replace", "test_thing.a"}},
		{ExitError, "-replace does not go with it", []string{"apply", "-refresh-only", "-replace", "test_thing.a"}},
		{ExitError, "flag provided but not defined", []string{"destroy", "-replace", "test_thing.a"}},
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
	_, stderr := run(t, ExitError, "", "-chdir="+live, "destroy", "-auto-approve", "-target", "file.a")
	wantContains(t, stderr, "-target needs -unit")
	stdout, _ := run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve", "-target", "file.a", "-replace", "file.a", "-unit", "two")
	wantContains(t, stdout, "file.a: replace done\nChanges applied: 1.")
}

func TestTargetOption(t *testing.T) {
	dir, files := several(t, "")
	const rest = "The rest was not looked at, and may have changes to make: plan again without -target.\n"
	for _, name := range []string{"a", "b", "secret"} {
		if err := os.Remove(filepath.Join(files, name)); err != nil {
			t.Fatal(err)
		}
	}
	one := `file.many["a"]`
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-target", one, "-target", one)
	wantAll(t, stdout, "Plan: 1 to create.\nLeft out by -target="+one+": hosts: 0, resources and actions: 3.\n"+rest)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-target", one)
	wantAll(t, stdout, "Changes applied: 1.\n"+rest)
	wantFile(t, filepath.Join(files, "a"), true)
	wantFile(t, filepath.Join(files, "b"), false)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1")
	wantAll(t, stdout, "  only for "+one+"\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1", "-json")
	wantAll(t, words(stdout), `"targets": [ "file.many[\"a\"]" ]`)

	// A saved plan keeps them, with what is replaced.
	file := filepath.Join(files, "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", file, "-target", "file.many", "-replace", one)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-target", one, file)
	wantAll(t, stderr, "a saved plan already tells what it is about")
	stdout, _ = run(t, ExitOK, "", "show", "-json", file)
	wantAll(t, stdout, `"targets"`, `"left_out"`, `"replace"`)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", file)
	wantAll(t, stdout, "Changes applied: 2.\n"+rest)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1")
	wantAll(t, stdout, "  only for file.many\n", "  asked to replace "+one+"\n")
	wantFile(t, filepath.Join(files, "secret"), false)

	// The same for a removal, which may be saved too.
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-destroy", "-target", "test_thing.a", "-out", file)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", file)
	wantAll(t, stdout, "test_thing.a: delete done\nChanges applied: 1.\n"+rest)
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-destroy", "-auto-approve", "-target", "file.many")
	wantAll(t, words(stderr), "cannot be removed before file.secret")
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-target", "file.many", "-target", "file.secret")
	wantFile(t, filepath.Join(files, "a"), false)

	run(t, ExitError, "", "-chdir="+dir, "plan", "-target", "many")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan", "-target", "file.none")
	wantAll(t, words(stderr), "nothing in the configuration nor in the state fits -target=file.none")
}
