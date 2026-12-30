// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstallAutocomplete(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	_, stderr := run(t, ExitError, "", "-install-autocomplete")
	wantContains(t, stderr, "there is no .bashrc")

	bash, zsh, fish := filepath.Join(home, ".bashrc"), filepath.Join(home, ".zshrc"), filepath.Join(home, ".config", "fish", "config.fish")
	target := filepath.Join(home, "dotfiles")
	overwrite(t, target, "alias a=b\n# tofa completion")
	if err := os.Symlink(target, bash); err != nil {
		t.Fatal(err)
	}
	overwrite(t, zsh, "")
	if err := os.Chmod(zsh, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(fish), 0o700); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", "-install-autocomplete")
	for _, path := range []string{bash, zsh, fish} {
		wantContains(t, stdout, "Added to "+path)
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		wantContains(t, string(text), "tofa completion ")
	}
	for shell, path := range map[string]string{"bash": bash, "zsh": zsh, "fish": fish} {
		if program, err := exec.LookPath(shell); err == nil {
			if said, err := exec.CommandContext(t.Context(), program, "-n", path).CombinedOutput(); err != nil {
				t.Errorf("%s refuses its file: %v, %s", shell, err, said)
			}
		}
	}
	_, stderr = run(t, ExitError, "", "-install-autocomplete")
	wantContains(t, stderr, "already installed")

	run(t, ExitOK, "", "-uninstall-autocomplete")
	wantText(t, target, "alias a=b\n# tofa completion\n")
	wantText(t, zsh, "")
	if info, err := os.Stat(zsh); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v and %v, want the permissions kept", info, err)
	}
	if info, err := os.Lstat(bash); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("got %v and %v, want the link kept", info, err)
	}
	_, stderr = run(t, ExitError, "", "-uninstall-autocomplete")
	wantContains(t, stderr, "no file of a shell")
	_, stderr = run(t, ExitError, "", "-install-autocomplete", "-uninstall-autocomplete")
	wantContains(t, stderr, "one of them")
}
