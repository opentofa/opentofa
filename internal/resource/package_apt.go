// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bufio"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// apt manages the packages of Debian and its derivatives.
type apt struct{}

func (apt) self() string { return "dpkg" }

func (apt) version(root, name string) (string, error) {
	status, err := output(root, "dpkg-query", "--show", "--showformat", "${db:Status-Status} ${Version}\n", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(status) {
		if version, installed := strings.CutPrefix(strings.TrimSpace(line), "installed "); installed {
			return version, nil
		}
	}
	return "", nil
}

func (apt) files(root, name string) ([]string, error) {
	list, err := output(root, "dpkg-query", "--listfiles", name)
	if err != nil {
		return nil, err
	}
	var paths []string
	for line := range strings.Lines(list) {
		// The other lines tell about diversions.
		if path := strings.TrimSuffix(line, "\n"); filepath.IsAbs(path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func (a apt) install(root, name, version string) error {
	if err := updateLists(root, "apt-get", "--quiet", "--option", "DPkg::Lock::Timeout=60", "update"); err != nil {
		return err
	}
	wanted := name
	arguments := []string{"install"}
	if version != "" {
		wanted += "=" + version
		arguments = append(arguments, "--allow-downgrades")
	}
	return a.run(root, name, "Inst", append(arguments, wanted)...)
}

func (a apt) remove(root, name string) error { return a.run(root, name, "Remv", "remove", name) }

// run runs apt-get, once a simulation has shown that it does what is asked to
// this very package, and removes no other one.
func (apt) run(root, name, step string, arguments ...string) error {
	options := append([]string{
		"--yes", "--quiet",
		"--option", "DPkg::Lock::Timeout=60",
		"--option", "Dpkg::Options::=--force-confdef",
		"--option", "Dpkg::Options::=--force-confold",
	}, arguments...)
	plan, err := output(root, "apt-get", append([]string{"--simulate"}, options...)...)
	if err != nil {
		return err
	}
	bare, _, _ := strings.Cut(name, ":")
	found := false
	var removed []string
	lines := bufio.NewScanner(strings.NewReader(plan))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 2 {
			continue
		}
		other, _, _ := strings.Cut(fields[1], ":")
		found = found || fields[0] == step && other == bare
		if fields[0] == "Remv" && other != bare {
			removed = append(removed, fields[1])
		}
	}
	if len(removed) > 0 {
		return wouldRemove(removed)
	}
	if !found {
		return fmt.Errorf("apt has no package named %s to handle", name)
	}
	_, err = output(root, "apt-get", options...)
	return err
}
