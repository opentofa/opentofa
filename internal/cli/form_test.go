// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state/statetest"
)

// inClear is the state block of a state in clear on this computer.
const inClear = "state \"local\" { encrypted = false }\n"

func bucketInClear(server *statetest.Server) string {
	return strings.TrimSuffix(stateBlock(server), "}\n") + "  encrypted = false\n}\n"
}

// secretly returns a configuration that manages a file with a secret content and has
// a sensitive output.
func secretly(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf(`host "me" { connection = "local" }
variable "password" {
  type      = string
  default   = "hunter2"
  sensitive = true
}
resource "file" "a" {
  host    = host.me
  path    = %q
  content = var.password
}
output "password" {
  value     = var.password
  sensitive = true
}
`, filepath.Join(t.TempDir(), "a"))
}

// ownKey gives the test its own key, which does not exist yet.
func ownKey(t *testing.T) (key string) {
	t.Helper()
	key = filepath.Join(t.TempDir(), "key.txt")
	t.Setenv("TOFA_KEY_FILE", key)
	return key
}

func wantAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: got %v, want no such file", path, err)
	}
}

// tellsSecret tells whether a file of a directory has the secret.
func tellsSecret(t *testing.T, dir string) (found bool) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		found = found || strings.Contains(string(text), "hunter2")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestStateInClear(t *testing.T) {
	server := statetest.New(t)
	for name, block := range map[string]string{"local": inClear, "bucket": bucketInClear(server)} {
		t.Run(name, func(t *testing.T) {
			key := ownKey(t)
			dir := configure(t, block+secretly(t))
			shown := ""
			for _, command := range [][]string{{"validate"}, {"plan"}, {"apply", "-auto-approve"}, {"plan"}, {"show", "-json"}, {"output"}} {
				stdout, stderr := run(t, ExitOK, "", append([]string{"-chdir=" + dir}, command...)...)
				shown += stdout + stderr
			}
			if strings.Contains(shown, "hunter2") || strings.Contains(shown, "key") || strings.Contains(shown, "will be") {
				t.Errorf("got a secret, a key or a change of the state in:\n%s", shown)
			}
			wantAbsent(t, key)
			text := string(server.Objects()["web/state.json"])
			if name == "local" {
				content, err := os.ReadFile(filepath.Join(dir, ".tofa", "state.json"))
				if err != nil {
					t.Fatal(err)
				}
				text = string(content)
			}
			wantContains(t, text, "\"value\": \"hunter2\"")
			// Nothing asks when nothing changes.
			run(t, ExitOK, "", "-chdir="+dir, "apply")
			run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
			wantAbsent(t, key)
		})
	}
}

func TestDefaultStateTellsNothing(t *testing.T) {
	key := ownKey(t)
	for _, block := range []string{"", "state \"local\" { encrypted = true }\n"} {
		dir := configure(t, block+strings.Replace(secretly(t), "  default   = \"hunter2\"\n", "", 1))
		t.Setenv("TOFA_VAR_password", "hunter2")
		stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
		if tellsSecret(t, dir) || strings.Contains(stdout, "hunter2") || strings.Contains(stdout, "The state") {
			t.Errorf("got a secret, or something new in %q", stdout)
		}
		wantAbsent(t, filepath.Join(dir, ".tofa", "state.json"))
	}
	if _, err := os.Stat(key); err != nil {
		t.Error(err)
	}
}

// TestChangeTheFormOfTheState adds the option, then removes it.
func TestChangeTheFormOfTheState(t *testing.T) {
	key := ownKey(t)
	text := secretly(t)
	dir := configure(t, text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	rewrite(t, dir, inClear+text)
	const notice = "will be written in clear"
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
	wantContains(t, stdout, notice)
	stdout, _ = run(t, ExitError, "no\n", "-chdir="+dir, "apply")
	wantContains(t, stdout, notice)
	wantContains(t, stdout, "Nothing was changed.")
	wantAbsent(t, filepath.Join(dir, ".tofa", "state.json"))

	run(t, ExitOK, "yes\n", "-chdir="+dir, "apply")
	wantAbsent(t, filepath.Join(dir, ".tofa", "state.age"))
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	if stdout != "No changes: the machines match the configuration.\n" {
		t.Errorf("got %q", stdout)
	}

	rewrite(t, dir, text)
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "The state is in clear and will be encrypted.")
	wantAbsent(t, key)
	// Nothing is exposed: nothing is asked.
	_, stderr := run(t, ExitOK, "", "-chdir="+dir, "apply")
	wantContains(t, stderr, "encrypted with a new key")
	if tellsSecret(t, filepath.Join(dir, ".tofa")) {
		t.Error("a secret is left in clear")
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "No changes")
}

// TestChangeTheFormWithOtherChanges keeps the former and the new contents.
func TestChangeTheFormWithOtherChanges(t *testing.T) {
	ownKey(t)
	text := secretly(t)
	dir := configure(t, text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	blocks := []string{inClear, "", inClear}
	for i, block := range blocks {
		rewrite(t, dir, block+strings.Replace(text, "hunter2", fmt.Sprintf("hunter2 %d", i), 1))
		run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
		contents, err := os.ReadDir(filepath.Join(dir, ".tofa", "contents"))
		if err != nil || len(contents) != i+2 {
			t.Errorf("got %d contents (%v), want all those that were applied, %d", len(contents), err, i+2)
		}
		if got := tellsSecret(t, filepath.Join(dir, ".tofa")); got != (block != "") {
			t.Errorf("%q: got a secret in clear: %v", block, got)
		}
	}
}

func TestForgetChangesTheFormOfTheState(t *testing.T) {
	ownKey(t)
	text := inClear + secretly(t)
	dir := configure(t, text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	rewrite(t, dir, strings.TrimPrefix(text, inClear))
	_, stderr := run(t, ExitOK, "", "-chdir="+dir, "state", "rm", "file.a")
	wantContains(t, stderr, "will be encrypted")
	wantContains(t, stderr, "encrypted with a new key")
	wantAbsent(t, filepath.Join(dir, ".tofa", "state.json"))
}

func TestMigrateInClear(t *testing.T) {
	server := statetest.New(t)
	key := ownKey(t)
	text := secretly(t)
	dir := configure(t, inClear+text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	rewrite(t, dir, bucketInClear(server)+text)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-migrate-state")
	wantContains(t, stdout, "The state was on this computer. It is now where the configuration keeps it, in clear: whoever")
	wantAbsent(t, key)

	// Another computer expects it to be encrypted.
	other := configure(t, stateBlock(server)+text)
	for _, command := range [][]string{{"plan"}, {"apply", "-auto-approve"}, {"show", "-json"}} {
		_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + other}, command...)...)
		wantContains(t, stderr, "is not encrypted, and the configuration expects it to be")
	}
	wantAbsent(t, key)
	stdout, stderr := run(t, ExitOK, "", "-chdir="+other, "init", "-migrate-state")
	wantContains(t, stdout, "It is now where the configuration keeps it.")
	wantContains(t, stderr, "encrypted with a new key")
	for name, content := range server.Objects() {
		if strings.Contains(string(content), "hunter2") {
			t.Errorf("%s has a secret", name)
		}
	}
	stdout, _ = run(t, ExitOK, "", "-chdir="+other, "plan")
	wantContains(t, stdout, "No changes")
}

// TestRemoteStateOfTheOtherForm reads a state in clear from a configuration whose
// state is encrypted, and the other way round.
func TestRemoteStateOfTheOtherForm(t *testing.T) {
	server := statetest.New(t)
	const output = "output \"a\" { value = \"hello\" }\n"
	const directory = "remote_state \"network\" { source = \"../network\" }\n"
	tests := []struct{ name, network, web string }{
		{"clear from encrypted", inClear + output, directory},
		{"encrypted from clear", output, inClear + directory},
		{"clear bucket", bucketInClear(server) + output, "remote_state \"network\" {\n" + bucketInClear(server) + "}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ownKey(t)
			network, web := neighbours(t, tt.network, tt.web+"output \"b\" { value = remote_state.network.a }\n")
			run(t, ExitOK, "", "-chdir="+network, "apply", "-auto-approve")
			stdout, _ := run(t, ExitOK, "", "-chdir="+web, "apply", "-auto-approve")
			wantContains(t, stdout, "b = \"hello\"")
		})
	}
	web := configure(t, "remote_state \"network\" {\n"+stateBlock(server)+"}\noutput \"b\" { value = remote_state.network.a }\n")
	_, stderr := run(t, ExitError, "", "-chdir="+web, "plan")
	wantContains(t, strings.Join(strings.Fields(stderr), " "), "set encrypted = false")
}
