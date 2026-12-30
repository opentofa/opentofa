// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The global options that change the files of the shells of the user.
var (
	installOption   = option{"install-autocomplete", "", "make bash, zsh and fish complete the commands, in the files that they read when they start"}
	uninstallOption = option{"uninstall-autocomplete", "", "undo what -install-autocomplete did"}
)

// completed is a file that a shell reads when it starts, and the line that completes tofa.
type completed struct{ path, line string }

// completedShells returns the files of the shells that the user has.
func completedShells() ([]completed, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	settings := os.Getenv("XDG_CONFIG_HOME")
	if settings == "" {
		settings = filepath.Join(home, ".config")
	}
	var found []completed
	for _, one := range []completed{
		{filepath.Join(home, ".bashrc"), "command -v tofa >/dev/null && source <(tofa completion bash)"},
		// The script needs compdef, which not every .zshrc loads.
		{filepath.Join(home, ".zshrc"), "command -v tofa >/dev/null && { (( $+functions[compdef] )) || { autoload -Uz compinit && compinit }; source <(tofa completion zsh) }"},
		{filepath.Join(settings, "fish", "config.fish"), "command -v tofa >/dev/null; and tofa completion fish | source"},
	} {
		// The file of fish may not exist although fish is used.
		_, err := os.Stat(one.path)
		if errors.Is(err, fs.ErrNotExist) && strings.HasSuffix(one.path, ".fish") {
			_, err = os.Stat(filepath.Dir(one.path))
		}
		if err == nil {
			one.line += completedMark
			found = append(found, one)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if len(found) == 0 {
		return nil, errors.New("there is no .bashrc, no .zshrc and no configuration of fish in " + home + ": see tofa completion -help")
	}
	return found, nil
}

// completedMark ends the lines that tofa wrote: no other one is removed.
const completedMark = " # tofa -install-autocomplete"

// installAutocomplete adds the line of each shell, or removes it.
func installAutocomplete(removes bool, stdout, stderr io.Writer) int {
	shells, err := completedShells()
	if err != nil {
		return failure(stderr, err)
	}
	count := 0
	for _, one := range shells {
		changed, err := one.set(!removes)
		if err != nil {
			return failure(stderr, err)
		}
		if !changed {
			continue
		}
		count++
		verb := "Added to "
		if removes {
			verb = "Removed from "
		}
		if code := printTo(stdout, verb+one.path+".\n"); code != ExitOK {
			return code
		}
	}
	switch {
	case count == 0 && removes:
		return failure(stderr, errors.New("no file of a shell has what -install-autocomplete adds"))
	case count == 0:
		return failure(stderr, errors.New("the completion is already installed"))
	}
	return printTo(stdout, "The shells that start from now on follow it.\n")
}

// set adds the line at the end of the file or removes it, and tells whether the file changed.
// The rest of the file, its permissions and the link that it may be are kept.
func (c completed) set(wanted bool) (bool, error) {
	content, err := os.ReadFile(c.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	lines := slices.Collect(bytes.Lines(content))
	isOurs := func(line []byte) bool { return strings.HasSuffix(strings.TrimRight(string(line), "\n"), completedMark) }
	if slices.ContainsFunc(lines, isOurs) == wanted {
		return false, nil
	}
	if !wanted {
		return true, c.write(bytes.Join(slices.DeleteFunc(lines, isOurs), nil))
	}
	if len(content) > 0 && content[len(content)-1] != '\n' {
		content = append(content, '\n')
	}
	return true, c.write(append(content, c.line+"\n"...))
}

// write replaces the file at once: a shell never reads half of it.
func (c completed) write(content []byte) error {
	path, mode := c.path, os.FileMode(0o644)
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".tofa-*")
	if err != nil {
		return err
	}
	_, err = temporary.Write(content)
	err = errors.Join(err, temporary.Chmod(mode), temporary.Sync(), temporary.Close())
	if err == nil {
		err = os.Rename(temporary.Name(), path)
	}
	if err != nil {
		_ = os.Remove(temporary.Name())
	}
	return err
}
