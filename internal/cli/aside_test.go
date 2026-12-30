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

// offline is a test with an ssh that reaches this computer, whatever the machine, unless it
// is off.
type offline struct {
	*testing.T
	ssh *transporttest.SSH
	// address is the one of the second machine, which is off first.
	address string
}

func newOffline(t *testing.T) *offline {
	o := &offline{T: t, ssh: transporttest.Install(t), address: transporttest.Unreachable}
	former := agents
	agents = transporttest.Agents(t)
	t.Cleanup(func() { agents = former })
	return o
}

// two declares a machine that answers and another one, each with a file, and an output of
// each file.
func (o *offline) two(directory string) string {
	return fmt.Sprintf(`host "here" { connection = "local" }
host "there" { address = %q }
resource "file" "a" {
  host    = host.here
  path    = "%[2]s/a"
  content = "a"
}
resource "file" "b" {
  host    = host.there
  path    = "%[2]s/b"
  content = "b"
}
output "a" { value = file.a.path }
output "b" { value = file.b.path }
`, o.address, directory)
}

func (o *offline) wantFiles(directory string, want ...string) {
	o.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		o.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		o.Errorf("got the files %q, want %q", got, want)
	}
}

func TestExitCodeOfWhatIsNotComplete(t *testing.T) {
	o := newOffline(t)
	files := t.TempDir()
	dir := configure(t, o.two(files))
	const told = "tofa: not complete: 2 set aside, as these machines cannot be reached: host.there\n"
	for _, args := range [][]string{{"plan"}, {"plan", "-detailed-exitcode"}, {"plan", "-json"}, {"plan", "-json", "-detailed-exitcode"}} {
		stdout, stderr := run(t, ExitError, "", append([]string{"-chdir=" + dir}, args...)...)
		wantContains(t, stderr, told)
		if len(args) > 1 && args[1] == "-json" {
			wantContains(t, stdout, `"unreachable":[{"hosts":["host.there"],"address":"unreachable"`)
		} else {
			wantContains(t, stdout, "host.there: unreachable\n")
		}
	}
	// It asks, and what can be made is made.
	stdout, _ := run(t, ExitError, "no\n", "-chdir="+dir, "apply")
	wantContains(t, stdout, "Nothing was changed.")
	o.wantFiles(files)
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stdout, "Changes applied: 1.")
	wantContains(t, stderr, told)
	o.wantFiles(files, "a")
	// It is the same without anything left to do.
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply")
	wantContains(t, stderr, told)
	run(t, ExitError, "", "-chdir="+dir, "plan", "-detailed-exitcode")

	o.address = "back"
	rewrite(t, dir, o.two(files))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	o.wantFiles(files, "a", "b")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-detailed-exitcode")
	o.address = transporttest.Unreachable
	rewrite(t, dir, o.two(files))
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "refresh")
	wantContains(t, stderr, "tofa: not complete: 1 set aside")
	stdout, _ = run(t, ExitError, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, stdout, "file.a: delete done")
	o.wantFiles(files, "b")
	t.Chdir(dir)
	stdout, _ = run(t, ExitOK, "", "state", "list")
	if stdout != "file.b\n" {
		t.Errorf("got %q in the state", stdout)
	}
}

// TestSavedPlanWithoutAMachine applies a plan that was saved while a machine was off, once
// it is back.
func TestSavedPlanWithoutAMachine(t *testing.T) {
	o := newOffline(t)
	files, file := t.TempDir(), filepath.Join(t.TempDir(), "plan")
	run(t, ExitError, "", "-chdir="+configure(t, o.two(files)), "plan", "-out", file)
	before := len(o.ssh.Started(t))
	stdout, stderr := run(t, ExitError, "", "-chdir="+configure(t, o.two(files)), "apply", file)
	wantContains(t, stdout, "file.b is set aside")
	wantContains(t, stderr, "tofa: not complete: 2 set aside")
	o.wantFiles(files, "a")
	if len(o.ssh.Started(t)) != before {
		t.Error("the machine that the plan leaves was contacted")
	}
}

func TestActionOnAnUnreachableMachine(t *testing.T) {
	o := newOffline(t)
	dir := configure(t, "host \"there\" { address = \""+o.address+"\" }\naction \"command\" \"x\" {\n  host = host.there\n  command = \"true\"\n}\n")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "run", "action.command.x", "-auto-approve")
	wantContains(t, stderr, "Unreachable host")
	if strings.Contains(stdout, "set aside") {
		t.Errorf("got %q, want an error for what was asked for", stdout)
	}
}

// TestStackWithoutAMachine has units that read what is set aside in another one, or
// something else of it, or that only come after it.
func TestStackWithoutAMachine(t *testing.T) {
	o := newOffline(t)
	base, files := t.TempDir(), t.TempDir()
	unit := func(name string) string {
		return "variable \"v\" { default = \"\" }\n" + strings.Replace(fileAt(filepath.Join(files, name)), `"a\n"`, "var.v", 1)
	}
	live := stackOf(t, map[string]string{"base": o.two(base), "good": unit("good"), "bad": unit("bad"), "after": unit("after"), "end": unit("end"), "alone": unit("alone")},
		map[string]string{"after": "unit.base", "end": "unit.bad"})
	if err := os.Rename(filepath.Join(live, "main.hcl"), filepath.Join(live, "stack.hcl")); err != nil {
		t.Fatal(err)
	}
	inputs := func(name, value string) {
		changeStack(t, live, "source = \"../"+name+"\"\n", "source = \"../"+name+"\"\n  inputs = { v = "+value+" }\n")
	}
	inputs("good", "unit.base.a")
	inputs("bad", "unit.base.b")
	file := filepath.Join(t.TempDir(), "plan")
	stdout, _ := run(t, ExitError, "", "-chdir="+live, "plan", "-out", file)
	for _, want := range []string{"it reads what is set aside in unit.base (b)", "it comes after unit.base, which is not complete", "unit.bad, which it needs, is set aside"} {
		wantContains(t, stdout, want)
	}
	// Those that need nothing of it can be planned, and so are applied.
	run(t, ExitError, "", "-chdir="+live, "apply", file)
	o.wantFiles(base, "a")
	o.wantFiles(files, "alone")

	stdout, stderr := run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve")
	wantContains(t, stdout, "it reads what is set aside in unit.base (b)")
	wantContains(t, stderr, "Not complete: ")
	o.wantFiles(files, "alone", "good")
	if tried := len(o.ssh.Started(t)); tried != 2 {
		t.Errorf("the machine was tried %d times by two commands", tried)
	}

	o.address = "back"
	rewrite(t, filepath.Join(live, "..", "base"), o.two(base))
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	o.wantFiles(files, "after", "alone", "bad", "end", "good")

	// What a unit that keeps something needs is not removed.
	changeStack(t, live, "depends_on = [unit.bad]", "depends_on = [unit.bad, unit.good]")
	end := func() {
		rewrite(t, filepath.Join(live, "..", "end"), "variable \"v\" { default = \"\" }\n"+o.two(files))
	}
	end()
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	o.address = transporttest.Unreachable
	end()
	stdout, _ = run(t, ExitError, "", "-chdir="+live, "destroy", "-auto-approve")
	wantContains(t, stdout, "unit.end, which needs it, is not complete")
	wantContains(t, stdout, "unit.bad, which needs it, is not complete")
	o.wantFiles(base, "a", "b")
	o.wantFiles(files, "b", "bad", "good")
}

func TestColorsOfWhatIsAside(t *testing.T) {
	text := paintPlan(screen{colors: true}, "host.a: unreachable\n  file.b is set aside\n\nNot complete: 1 set aside because of a machine that cannot be reached.\n")
	if strings.Count(text, yellow) != 2 || !strings.Contains(text, "\n  file.b is set aside\n") {
		t.Errorf("got %q", text)
	}
}

// TestStackTriesAMachineOnce has two units with the same machine, one after the other.
func TestStackTriesAMachineOnce(t *testing.T) {
	o := newOffline(t)
	first, second := t.TempDir(), t.TempDir()
	live := stackOf(t, map[string]string{"first": o.two(first), "second": "variable \"v\" { default = \"\" }\n" + o.two(second)}, nil)
	rewrite(t, live, "unit \"first\" { source = \"../first\" }\nunit \"second\" {\n  source = \"../second\"\n  inputs = { v = unit.first.a }\n}\n")
	run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve")
	o.wantFiles(first, "a")
	o.wantFiles(second, "a")
	if tried := len(o.ssh.Started(t)); tried != 1 {
		t.Errorf("the machine was tried %d times, want once", tried)
	}
}
