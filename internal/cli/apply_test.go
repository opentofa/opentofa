// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// run runs a command and checks its exit code; it returns its outputs.
// runFrom runs a command, then goes back to the directory that -chdir left.
func runFrom(t *testing.T, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t.Helper()
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(here); err != nil {
			t.Fatal(err)
		}
	}()
	return Run(args, stdin, stdout, stderr)
}

func run(t *testing.T, code int, stdin string, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if got := runFrom(t, args, strings.NewReader(stdin), &out, &errs); got != code {
		t.Fatalf("%v: got the exit code %d, want %d\n%s%s", args, got, code, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

// managed returns a configuration that manages a file, and the file.
func managed(t *testing.T) (dir, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "motd")
	return configure(t, fmt.Sprintf("host \"me\" { connection = \"local\" }\n"+
		"resource \"file\" \"motd\" {\n  host = host.me\n  path = %q\n  content = \"hello\\n\"\n}\n", path)), path
}

func wantContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("got %q, want %q in it", got, want)
	}
}

func TestPlanThenApply(t *testing.T) {
	dir, path := managed(t)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "Plan: 1 to create.")

	for _, answer := range []string{"", "no\n", "y\n"} {
		stdout, _ = run(t, ExitError, answer, "-chdir="+dir, "apply")
		wantContains(t, stdout, "Nothing was changed.")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want no file without a confirmation", err)
	}

	stdout, _ = run(t, ExitOK, "yes\n", "-chdir="+dir, "apply")
	wantContains(t, stdout, "file.motd: create done\nChanges applied: 1.\n")
	if content, err := os.ReadFile(path); err != nil || string(content) != "hello\n" {
		t.Errorf("got %q (%v)", content, err)
	}

	for _, command := range []string{"plan", "apply"} {
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, command)
		if want := "No changes: the machines match the configuration.\n"; stdout != want {
			t.Errorf("%s: got %q, want %q", command, stdout, want)
		}
	}
}

func TestApplyWithoutAsking(t *testing.T) {
	dir, path := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

func TestApplyFailures(t *testing.T) {
	dir, path := managed(t)
	saved, _, err := store(source{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := saved.Lock()
	if err != nil {
		t.Fatal(err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stderr, "locked by another process")
	if err := errors.Join(unlock(), os.Remove(filepath.Dir(path))); err != nil {
		t.Fatal(err)
	}
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stderr, "tofa: file.motd: ")
}

// fakeSSH puts a script in place of ssh.
func fakeSSH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPlanReportsErrors(t *testing.T) {
	_, stderr := run(t, ExitError, "", "-chdir="+configure(t, "a = 1\n"), "plan")
	wantContains(t, stderr, "main.hcl line 1")
	fakeSSH(t, "echo no route >&2; exit 255")
	remote := configure(t, "host \"web\" { address = \"a\" }\nresource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  content = \"\"\n}\n")
	_, stderr = run(t, ExitError, "", "-chdir="+remote, "plan")
	wantContains(t, stderr, "cannot reach a: no route")
	_, stderr = run(t, ExitError, "", "plan", "-auto-approve")
	wantContains(t, stderr, "-auto-approve")
}

func TestHostKeyThatDiffers(t *testing.T) {
	const shown, expected = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
	fakeSSH(t, `[ "$1" = -G ] && { echo hostkeyalgorithms ssh-ed25519; exit 0; }; echo "tofa-host-key ssh-ed25519 `+shown+`" >&2; echo Host key verification failed. >&2; exit 255`)
	remote := configure(t, "host \"web\" {\n  address = \"a\"\n  host_key = \""+expected+"\"\n}\nresource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  content = \"\"\n}\n")
	_, stderr := run(t, ExitError, "", "-chdir="+remote, "plan")
	// The lines of an error are cut.
	stderr = strings.Join(strings.Fields(stderr), " ")
	wantContains(t, stderr, "cannot reach a: its SSH server shows the key "+shown+" (ssh-ed25519), and host_key expects "+expected)
	if strings.Contains(stderr, "verification failed") {
		t.Errorf("got %q, want no more than what it means", stderr)
	}
}

func TestSSHConfig(t *testing.T) {
	fakeSSH(t, `echo "$@" >&2; exit 255`)
	remote := configure(t, "host \"web\" { address = \"a\" }\nresource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  content = \"\"\n}\n")
	for _, command := range []string{"plan", "apply"} {
		_, stderr := run(t, ExitError, "", "-chdir="+remote, command, "-ssh-config", "lab.conf")
		wantContains(t, stderr, "-F lab.conf")
	}
	run(t, ExitError, "", "validate", "-ssh-config", "lab.conf", remote)
}

func TestDestroy(t *testing.T) {
	dir, path := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	run(t, ExitError, "no\n", "-chdir="+dir, "destroy")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("got %v, want the file to stay without a confirmation", err)
	}
	stdout, _ := run(t, ExitOK, "yes\n", "-chdir="+dir, "destroy")
	wantContains(t, stdout, "Plan: 1 to delete.")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want no file", err)
	}
}

// TestDestroyLeavesObjects tells the objects that nothing manages any more, and fails unless
// they are accepted.
func TestDestroyLeavesObjects(t *testing.T) {
	for _, command := range [][]string{{"destroy"}, {"apply", "-destroy"}} {
		for want, more := range map[int][]string{ExitError: nil, ExitOK: {"-suppress-forget-errors"}} {
			path := filepath.Join(t.TempDir(), "f")
			dir := configure(t, fmt.Sprintf("host \"me\" { connection = \"local\" }\nresource \"file\" \"a\" {\n  host = host.me\n  path = %q\n  content = \"x\"\n  lifecycle { destroy = false }\n}\n", path))
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
			_, stderr := run(t, want, "", slices.Concat([]string{"-chdir=" + dir}, command, []string{"-auto-approve"}, more)...)
			if want == ExitError {
				wantContains(t, stderr, "nothing manages it any more: file.a.")
			}
			if _, err := os.Stat(path); err != nil {
				t.Error(err)
			}
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "list")
			if stdout != "" {
				t.Errorf("got %q in the state, want nothing", stdout)
			}
		}
	}
	_, stderr := run(t, ExitError, "", "destroy", "web.plan")
	wantContains(t, stderr, "tofa plan -destroy -out=FILE")
}

// TestRefusedOptions checks that an option of tofu that tofa does not have tells why.
func TestRefusedOptions(t *testing.T) {
	for want, args := range map[string][]string{
		"no rules to choose":         {"plan", "-lint=all"},
		"tofa state pull":            {"apply", "-state=x"},
		"tofa has no -backup here":   {"state", "mv", "-backup=x", "a", "b"},
		"no import block":            {"plan", "-generate-config-out=x"},
		"no signature to check":      {"init", "-plugin-dir=x"},
		"the state block has all":    {"init", "-backend-config=x=y"},
		"choose it with -chdir=DIR":  {"import", "-config=x", "a", "b"},
		"not with events":            {"console", "-json"},
		"TOFA_CACHE_DIR=DIR tofa in": {"providers", "lock", "-fs-mirror=x"},
	} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, want)
	}
}

func TestRunAndWaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ran")
	dir := configure(t, fmt.Sprintf("host \"me\" { connection = \"local\" }\naction \"command\" \"touch\" {\n  host = host.me\n  command = \"touch %s\"\n}\n", path))
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	run(t, ExitError, "no\n", "-chdir="+dir, "run", "action.command.touch")
	if _, err := os.Stat(path); err == nil {
		t.Error("the action ran without a confirmation")
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "run", "action.command.touch", "-auto-approve", "-wave", "1")
	wantContains(t, stdout, "Waves: me.")
	wantContains(t, stdout, "action.command.touch: run done")
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	run(t, ExitError, "", "run")
	run(t, ExitError, "", "-chdir="+dir, "apply", "-wave", "-1")
}

// TestNothingIsMadeOfAMissingDirectory names a configuration, or a saved plan, that is not
// there.
func TestNothingIsMadeOfAMissingDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.plan")
	for _, args := range [][]string{{"apply"}, {"apply", "-auto-approve"}, {"destroy", "-auto-approve"}, {"refresh"}, {"state", "rm", "file.a"}, {"init", "-migrate-state"}, {"plan"}, {"show", "-json"}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + missing}, args...)...)
		wantContains(t, stderr, missing+": no such file or directory")
		wantAbsent(t, missing)
	}
}

func TestApplyDestroy(t *testing.T) {
	dir, path := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	stdout, _ := run(t, ExitError, "no\n", "-chdir="+dir, "apply", "-destroy")
	wantContains(t, stdout, "file.motd on me: delete")
	wantFile(t, path, true)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-destroy", "-refresh-only")
	wantContains(t, stderr, "apply takes either -destroy or -refresh-only")

	file := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", file)
	// It would not remove anything.
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-destroy", file)
	wantContains(t, stderr, "a saved plan already tells what is done: apply takes no -destroy with it")
	wantFile(t, path, true)

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-destroy", "-auto-approve")
	wantContains(t, stdout, "file.motd: delete done\nChanges applied: 1.")
	wantFile(t, path, false)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1")
	wantContains(t, stdout, "  destroy: done\n")
}

func makeDirectories(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}
