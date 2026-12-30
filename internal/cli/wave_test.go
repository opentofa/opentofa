// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWaveOptions(t *testing.T) {
	dir, path := managed(t)
	for _, command := range []string{"plan", "apply", "destroy"} {
		_, stderr := run(t, ExitUsage, "", "-chdir="+dir, command, "-max-failures", "1")
		wantContains(t, stderr, "it needs -wave")
		_, stderr = run(t, ExitUsage, "", "-chdir="+dir, command, "-wave", "1", "-max-failures", "101%")
		wantContains(t, stderr, "from 0% to 100%")
		run(t, ExitUsage, "", "-chdir="+dir, command, "-wave", "-1")
	}
	run(t, ExitUsage, "", "-chdir="+dir, "run", "action.command.a", "-wave", "1", "-max-failures", "1")

	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-wave", "1", "-max-failures", "50%")
	wantContains(t, stdout, "Waves: me.\n  the next ones are not started when more than 50% of the machines of a wave fail\n")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-wave", "1", "-json")
	var shown struct {
		Waves struct {
			Hosts       [][]string
			MaxFailures string `json:"max_failures"`
		}
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil || len(shown.Waves.Hosts) != 1 || shown.Waves.MaxFailures != "0" {
		t.Errorf("got %+v (%v), want one wave without any failure", shown, err)
	}
	stdout, _ = run(t, ExitError, "no\n", "-chdir="+dir, "apply", "-wave", "1")
	// They are shown before the question.
	if waves := strings.Index(stdout, "Waves: me."); waves < 0 || waves > strings.Index(stdout, "Type yes") {
		t.Errorf("got %q, want the waves before the question", stdout)
	}

	// A saved plan keeps them, and takes no other ones.
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-wave", "1", "-out", planFile)
	stdout, _ = run(t, ExitOK, "", "show", planFile)
	wantContains(t, stdout, "Waves: me.")
	_, stderr := run(t, ExitUsage, "", "-chdir="+dir, "apply", "-wave", "2", planFile)
	wantContains(t, stderr, "already has its waves")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "Waves: me.")
	wantText(t, path, "hello\n")

	// A plan without any still accepts them.
	overwrite(t, path, "drift")
	other := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", other)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-wave", "2", "-max-failures", "1", other)
	wantContains(t, stdout, "when more than 1 of the machines of a wave fail")
}

// TestWavesOfAStack has a first unit that cannot be changed, and another one that does not
// depend on it: it only starts when the failure is allowed.
func TestWavesOfAStack(t *testing.T) {
	files := t.TempDir()
	live := stackOf(t, map[string]string{"a": fileAt(filepath.Join(files, "none", "a")), "b": fileAt(filepath.Join(files, "b"))}, nil)
	planFile := filepath.Join(t.TempDir(), "plan")
	for _, arguments := range [][]string{{"-auto-approve", "-wave", "1"}, {planFile}} {
		if arguments[0] == planFile {
			run(t, ExitOK, "", "-chdir="+live, "plan", "-wave", "1", "-out", planFile)
			_, stderr := run(t, ExitUsage, "", "-chdir="+live, "apply", "-wave", "2", planFile)
			wantContains(t, stderr, "already has its waves")
		}
		stdout, stderr := run(t, ExitError, "", append([]string{"-chdir=" + live, "apply"}, arguments...)...)
		wantContains(t, stdout, "== unit.a\n")
		wantContains(t, stderr, "wave 1 of 1: 1 of its 1 machines failed")
		wantContains(t, stderr, "Not done: unit.b.")
		wantAbsent(t, files+"/b")
	}
	_, stderr := run(t, ExitError, "", "-chdir="+live, "apply", "-auto-approve", "-wave", "1", "-max-failures", "1")
	wantContains(t, stderr, "stopped at unit.a")
	wantText(t, files+"/b", "a\n")
}

// TestStoppedWaves goes on after waves that stopped, with a saved plan, and forgets a host.
func TestStoppedWaves(t *testing.T) {
	newOffline(t)
	files := t.TempDir()
	dir, text := t.TempDir(), ""
	for _, name := range []string{"a", "b", "c"} {
		text += "host \"" + name + "\" {\n  address = \"" + name + "\"\n}\n" +
			"resource \"file\" \"" + name + "\" {\n  host = host." + name + "\n  path = \"" + filepath.Join(files, name) + "\"\n  content = \"1\\n\"\n}\n" +
			"action \"health_check\" \"" + name + "\" {\n  host = host." + name + "\n  command = \"test ! -e " + filepath.Join(files, "broken") + "\"\n  tries = 1\n}\n"
	}
	overwrite(t, filepath.Join(dir, "main.hcl"), text)
	overwrite(t, filepath.Join(files, "broken"), "")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-wave", "1")
	wantContains(t, stderr, "wave 1 of 3: 1 of its 1 machines failed")
	wantAbsent(t, filepath.Join(files, "b"))

	planFile := filepath.Join(t.TempDir(), "plan")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	wantContains(t, stdout, "Waves: a | b, c.")
	wantContains(t, stdout, "first, as the last apply did not finish them: a")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "wave 1 of 2: 1 of its 1 machines failed")
	wantAbsent(t, filepath.Join(files, "b"))

	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "host.a")
	wantContains(t, stdout, "host.a: the next apply no longer starts with it")
	if err := os.Remove(filepath.Join(files, "broken")); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	if strings.Contains(stdout, "Waves:") {
		t.Errorf("got waves in %s", stdout)
	}
	wantText(t, filepath.Join(files, "c"), "1\n")
}
