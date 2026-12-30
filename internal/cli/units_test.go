// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// stackOf writes a stack and the configurations of its units, by name, and returns its
// directory. The stack gives the units their dependencies.
func stackOf(t *testing.T, units, depends map[string]string) string {
	t.Helper()
	parent := t.TempDir()
	text := ""
	for name, unit := range units {
		if err := os.Mkdir(filepath.Join(parent, name), 0o700); err != nil {
			t.Fatal(err)
		}
		rewrite(t, filepath.Join(parent, name), unit)
		text += fmt.Sprintf("unit %q {\n  source = \"../%s\"\n  depends_on = [%s]\n}\n", name, name, depends[name])
	}
	live := filepath.Join(parent, "live")
	if err := os.Mkdir(live, 0o700); err != nil {
		t.Fatal(err)
	}
	rewrite(t, live, text)
	return live
}

func fileAt(path string) string {
	return fmt.Sprintf("host \"me\" { connection = \"local\" }\nresource \"file\" \"a\" {\n  host = host.me\n  path = %q\n  content = \"a\\n\"\n}\n", path)
}

// TestUnitsTogether has a unit make an object that ends once the next one is applied.
func TestUnitsTogether(t *testing.T) {
	objects := t.TempDir()
	slow := "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \"" + objects + "\" }\nresource \"test_thing\" \"slow\" { name = \"slow\" }\n"
	live := stackOf(t, map[string]string{"a": slow, "b": fileAt(filepath.Join(objects, "go"))}, nil)
	providertest.Link(t, filepath.Join(live, "..", "a"))
	stdout, _ := run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	for _, title := range []string{"== unit.a\n", "== unit.b\n"} {
		if strings.Count(stdout, title) != 1 {
			t.Errorf("got the lines of a unit in several places in:\n%s", stdout)
		}
	}
	wantContains(t, stdout, "test_thing.slow: create done")
	wantContains(t, stdout, "file.a: create done")
	// The plan is always in the same order.
	stdout, _ = run(t, ExitOK, "", "-chdir="+live, "plan")
	if want := "No changes: the machines match the configuration.\n"; stdout != "== unit.a\n"+want+"\n== unit.b\n"+want {
		t.Errorf("got:\n%s", stdout)
	}
}

// TestUnitsAfterAFailure has a unit fail: what depends on it is not started, and the
// others are done.
func TestUnitsAfterAFailure(t *testing.T) {
	files := t.TempDir()
	units := map[string]string{}
	for name, path := range map[string]string{"a": "none/a", "b": "b", "c": "c", "d": "d", "e": "e"} {
		units[name] = fileAt(filepath.Join(files, path))
	}
	live := stackOf(t, units, map[string]string{"b": "unit.a", "c": "unit.b", "e": "unit.d"})
	for _, parallelism := range []string{"1", "10"} {
		stdout, stderr := run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve", "-parallelism", parallelism)
		wantContains(t, stderr, "stopped at unit.a. For a command on it only, add -unit=a.\nNot done: unit.b, unit.c.\n")
		if strings.Contains(stdout, "unit.b") || strings.Contains(stdout, "unit.c") {
			t.Errorf("got a unit that was not started in:\n%s", stdout)
		}
		wantAbsent(t, files+"/b")
		wantText(t, files+"/d", "a\n")
		wantText(t, files+"/e", "a\n")
		run(t, ExitOK, "", "-chdir="+live, "destroy", "-auto-approve")
	}

	if err := os.Mkdir(files+"/none", 0o700); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	// What a unit that is still there needs stays too.
	overwrite(t, filepath.Join(live, "..", "c", "main.hcl"), strings.Replace(units["c"], "content", "lifecycle { prevent_destroy = true }\n  content", 1))
	_, stderr := run(t, ExitError, "", "-chdir="+live, "destroy", "-auto-approve")
	wantContains(t, stderr, "Not done: unit.b, unit.a.")
	for path, there := range map[string]bool{"none/a": true, "b": true, "c": true, "d": false, "e": false} {
		if _, err := os.Stat(filepath.Join(files, path)); (err == nil) != there {
			t.Errorf("%s: got %v, want it there: %t", path, err, there)
		}
	}
}

// TestUnitsAskOneByOne answers the questions of units that do not depend on each other.
func TestUnitsAskOneByOne(t *testing.T) {
	files := t.TempDir()
	units := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		units[name] = fileAt(filepath.Join(files, name))
	}
	live := stackOf(t, units, nil)
	stdout, stderr := run(t, ExitError, "yes\nno\nyes\n", "-chdir="+live, "apply")
	left, err := os.ReadDir(files)
	if err != nil || len(left) != 2 || strings.Count(stdout, "Nothing was changed.") != 1 || strings.Count(stderr, "stopped at ") != 1 {
		t.Errorf("got %v (%v) after:\n%s%s", left, err, stdout, stderr)
	}
	// Each question comes after the plan of its unit.
	for i, part := range strings.Split(stdout, "Type yes to apply these changes:")[:3] {
		if !strings.HasSuffix(part, "Plan: 1 to create.\n") {
			t.Errorf("question %d comes after:\n%s", i, part)
		}
	}
}
