// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// pacman manages the packages of Arch Linux and its derivatives.
type pacman struct{}

func (pacman) self() string { return "pacman" }

func (pacman) version(root, name string) (string, error) {
	list, err := output(root, "pacman", "--query", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && strings.Contains(err.Error(), "was not found") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// pacman also answers with the package that provides the name.
	if versions := versionsOf(list, name); len(versions) > 0 {
		return versions[0], nil
	}
	return "", nil
}

func (pacman) installed(root string) (map[string]string, error) {
	list, err := output(root, "pacman", "--query")
	return allVersions(list), err
}

func (pacman) files(root string, names ...string) ([]string, error) {
	list, err := output(root, "pacman", append([]string{"--query", "--list", "--quiet"}, names...)...)
	if err != nil {
		return nil, err
	}
	var paths []string
	for line := range strings.Lines(list) {
		// The directories end with a slash.
		if path := strings.TrimSuffix(line, "\n"); !strings.HasSuffix(path, "/") {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// install does not update the lists of packages: without an upgrade of the
// whole machine, that can break it.
func (pacman) install(root, name, version string) error {
	options := []string{"--sync", "--noconfirm", name}
	list, err := output(root, "pacman", append([]string{"--print", "--print-format", "%n %v"}, options...)...)
	if err != nil {
		return outdated(err)
	}
	// pacman would also take a group or what another package provides.
	versions := versionsOf(list, name)
	if len(versions) == 0 {
		return fmt.Errorf("pacman has no package named %s", name)
	}
	if version != "" && versions[0] != version {
		return fmt.Errorf("pacman only has the version %s of %s", versions[0], name)
	}
	// It refuses by itself to remove a package that is in conflict.
	if _, err = output(root, "pacman", append([]string{"--quiet", "--noprogressbar"}, options...)...); err != nil {
		return outdated(err)
	}
	return nil
}

func outdated(err error) error {
	for _, text := range []string{"target not found", "does not exist", "failed to retrieve", "failed retrieving"} {
		if strings.Contains(err.Error(), text) {
			return fmt.Errorf("%w\nThe lists of packages may be too old: upgrade the machine with pacman -Syu, which tofa never does", err)
		}
	}
	return err
}

// remove fails when another package needs one of these.
func (pacman) remove(root string, purge bool, names ...string) error {
	options := []string{"--remove", "--noconfirm", "--noprogressbar"}
	if purge {
		// Without it, the configuration files that were changed are kept as .pacsave.
		options = append(options, "--nosave")
	}
	_, err := output(root, "pacman", append(options, names...)...)
	return err
}

func (pacman) unneeded(root string) ([]string, error) {
	list, err := output(root, "pacman", "--query", "--deps", "--unrequired", "--quiet")
	var exit *exec.ExitError
	// There is none.
	if errors.As(err, &exit) && exit.ExitCode() == 1 && list == "" && !strings.Contains(err.Error(), "error:") {
		return nil, nil
	}
	return strings.Fields(list), err
}

// parts returns nothing: a package is seldom split, and pacman does not tell the
// source of one.
func (pacman) parts(string, string) ([]string, error) { return nil, nil }

func (pacman) owners(root string) (map[string][]string, error) {
	list, err := output(root, "pacman", "--query", "--list")
	return ownersIn(list), err
}

func (pacman) configuration(root string, names ...string) (map[string]fileStatus, error) {
	list, err := output(root, "pacman", append([]string{"--query", "--info", "--info"}, names...)...)
	if err != nil {
		return nil, err
	}
	status, inside := map[string]fileStatus{}, false
	for line := range strings.Lines(list) {
		line = strings.TrimSuffix(line, "\n")
		// The other files are on the next lines, without a title.
		if !strings.HasPrefix(line, " ") {
			var title string
			title, line, _ = strings.Cut(line, ":")
			inside = strings.TrimSpace(title) == "Backup Files"
		}
		path, state, ok := cutLast(strings.TrimSpace(line), " [")
		if !inside || !ok {
			continue
		}
		switch state {
		case "unmodified]":
			status[path] = unchanged
		case "modified]":
			status[path] = changed
		case "missing]":
			status[path] = missing
		default:
			status[path] = unreadable
		}
	}
	return status, nil
}

// cutLast cuts a text around the last separator.
func cutLast(text, separator string) (before, after string, found bool) {
	if at := strings.LastIndex(text, separator); at >= 0 {
		return text[:at], text[at+len(separator):], true
	}
	return text, "", false
}
