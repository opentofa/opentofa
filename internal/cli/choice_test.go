// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// chosen declares two hosts of this computer with a label, each with a file in a directory,
// and an output of each file. The content of the second one is given.
func chosen(directory, two string) string {
	return fmt.Sprintf(`host "one" {
  connection = "local"
  labels     = { role = "web", site = "paris" }
}
host "two" {
  address = "two"
  labels  = { role = "db", site = "paris" }
}
resource "file" "one" {
  host    = host.one
  path    = "%[1]s/one"
  content = "1"
}
resource "file" "two" {
  host    = host.two
  path    = "%[1]s/two"
  content = %[2]q
}
output "one" { value = file.one.content }
output "two" { value = file.two.content }
`, directory, two)
}

func TestChoiceOptions(t *testing.T) {
	o := newOffline(t)
	files := t.TempDir()
	dir := configure(t, chosen(files, "2"))
	for _, tt := range []struct {
		code int
		want string
		args []string
	}{
		{ExitError, "a label is given as NAME=VALUE", []string{"plan", "-label", "role"}},
		{ExitError, "a label is given as NAME=VALUE", []string{"apply", "-label", "=web"}},
		{ExitError, "a host is given by its name", []string{"destroy", "-host", ""}},
		{ExitError, "flag provided but not defined", []string{"run", "action.command.x", "-host", "one"}},
		{ExitError, "no host fits -host=three", []string{"plan", "-host", "three"}},
		{ExitError, "no host fits -label role=x", []string{"apply", "-auto-approve", "-label", "role=x"}},
		{ExitError, "no host fits -host=one -label role=db together", []string{"destroy", "-host", "one", "-label", "role=db"}},
		{ExitError, "no host fits -host=three", []string{"refresh", "-host", "three"}},
	} {
		_, stderr := run(t, tt.code, "", append([]string{"-chdir=" + dir}, tt.args...)...)
		wantContains(t, strings.Join(strings.Fields(stderr), " "), tt.want)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-host", "host.one")
	wantContains(t, stdout, "Left out by -host=one: hosts: 1, resources and actions: 1.\n")
	o.wantFiles(files, "one")
	if len(o.ssh.Started(t)) > 0 {
		t.Error("the host that is left out was contacted")
	}
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-detailed-exitcode", "-label", "role=web")
	run(t, ExitChanges, "", "-chdir="+dir, "plan", "-detailed-exitcode", "-label", "role=db")

	file := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", file, "-label", "site=paris", "-label", "role=db")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-host", "one", file)
	wantContains(t, stderr, "a saved plan already has its hosts")
	if err := os.Remove(filepath.Join(files, "one")); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "apply", file)
	o.wantFiles(files, "two")
	run(t, ExitOK, "", "-chdir="+dir, "refresh", "-host", "one")
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-host", "two")
	o.wantFiles(files)
}

// TestChoiceInAStack has a unit that reads an output of another one.
func TestChoiceInAStack(t *testing.T) {
	o := newOffline(t)
	base, files := t.TempDir(), t.TempDir()
	reader := "variable \"v\" { default = \"\" }\nhost \"reader\" {\n  connection = \"local\"\n  labels = { role = \"web\" }\n}\n" +
		"resource \"file\" \"a\" {\n  host = host.reader\n  path = \"" + files + "/a\"\n  content = var.v\n}\n"
	live := stackOf(t, map[string]string{"base": chosen(base, "2"), "reader": reader}, nil)
	stack := func(output string) {
		rewrite(t, live, "unit \"base\" { source = \"../base\" }\nunit \"reader\" {\n  source = \"../reader\"\n  inputs = { v = unit.base."+output+" }\n}\n")
	}
	stack("two")
	for _, args := range [][]string{{"plan"}, {"apply", "-auto-approve"}, {"plan", "-json"}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + live}, append(args, "-host", "one", "-host", "nobody")...)...)
		wantContains(t, stderr, "no host of the stack fits -host=nobody")
	}
	o.wantFiles(base)
	// The other unit cannot be planned yet, and is not asked for.
	stdout, _ := run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve", "-host", "two")
	wantContains(t, stdout, "== unit.reader\n")
	o.wantFiles(base, "two")
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	wantText(t, filepath.Join(files, "a"), "2")

	// An output of a unit without any chosen host stays, whatever it comes from.
	overwrite(t, filepath.Join(live, "..", "reader", "extra.hcl"), "output \"more\" { value = 1 }\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve", "-host", "one")
	if strings.Contains(stdout, "more: ") {
		t.Errorf("got an output of a unit that is left out in:\n%s", stdout)
	}

	// The value that it reads is the one of a host that is left out.
	rewrite(t, filepath.Join(live, "..", "base"), chosen(base, "3"))
	overwrite(t, filepath.Join(files, "a"), "drift")
	_, stderr := run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve", "-label", "role=web")
	wantContains(t, stderr, "it reads two of unit.base, which comes from what is left out by -label role=web and has changes to make")
	wantText(t, filepath.Join(files, "a"), "drift")
	stack("one")
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve", "-label", "role=web")
	wantText(t, filepath.Join(files, "a"), "1")
	wantText(t, filepath.Join(base, "two"), "2")

	// So is one that comes from no host, as its whole unit is left out.
	level := filepath.Join(live, "..", "base", "level.hcl")
	overwrite(t, level, "output \"level\" { value = \"4\" }\n")
	stack("level")
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	wantText(t, filepath.Join(files, "a"), "4")
	overwrite(t, level, "output \"level\" { value = \"5\" }\n")
	overwrite(t, filepath.Join(files, "a"), "drift")
	_, stderr = run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve", "-host", "reader")
	wantContains(t, stderr, "it reads level of unit.base, which comes from what is left out by -host=reader and has changes to make")
	wantText(t, filepath.Join(files, "a"), "drift")

	// What is left of a unit may need the other one.
	_, stderr = run(t, ExitError, "", "-chdir="+live, "destroy", "-auto-approve", "-host", "one")
	wantContains(t, stderr, "unit.reader, which needs it, still has what is left out by -host=one")
	o.wantFiles(base, "one", "two")
	run(t, ExitOK, "", "-chdir="+live, "destroy", "-auto-approve", "-label", "role=web")
	o.wantFiles(files)
	o.wantFiles(base, "two")
}

func TestChosenHostOff(t *testing.T) {
	o := newOffline(t)
	files := t.TempDir()
	dir := configure(t, strings.Replace(chosen(files, "2"), `address = "two"`, `address = "`+transporttest.Unreachable+`"`, 1))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-host", "one")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-host", "two")
	wantContains(t, stdout, "Left out by -host=two: ")
	wantContains(t, stderr, "not complete: 2 set aside")
	o.wantFiles(files, "one")
}
