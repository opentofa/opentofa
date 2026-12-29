// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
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

func (apt) installed(root string) (map[string]string, error) {
	list, err := output(root, "dpkg-query", "--show", "--showformat", "${db:Status-Status} ${Package} ${Architecture} ${Version}\n")
	if err != nil {
		return nil, err
	}
	native := ""
	var all [][]string
	for line := range strings.Lines(list) {
		if fields := strings.Fields(line); len(fields) == 4 && fields[0] == "installed" {
			all = append(all, fields)
			if fields[1] == "dpkg" {
				native = fields[2]
			}
		}
	}
	versions := map[string]string{}
	for _, fields := range all {
		name := fields[1]
		// As apt names them.
		if fields[2] != native && fields[2] != "all" {
			name += ":" + fields[2]
		}
		versions[name] = fields[3]
	}
	return versions, nil
}

func (apt) files(root string, names ...string) ([]string, error) {
	list, err := output(root, "dpkg-query", append([]string{"--listfiles"}, names...)...)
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
	return a.run(root, []string{name}, "Inst", append(arguments, wanted)...)
}

func (a apt) remove(root string, purge bool, names ...string) error {
	verb, step := "remove", "Remv"
	if purge {
		verb, step = "purge", "Purg"
	}
	return a.run(root, names, step, append([]string{verb}, names...)...)
}

func (apt) unneeded(root string) ([]string, error) {
	plan, err := output(root, "apt-get", "--simulate", "--quiet", "autoremove")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(plan) {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "Remv" {
			names = append(names, fields[1])
		}
	}
	return names, nil
}

// run runs apt-get, once a simulation has shown that it does what is asked to
// these very packages, and removes no other one.
func (apt) run(root string, names []string, step string, arguments ...string) error {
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
	missing := map[string]bool{}
	for _, name := range names {
		missing[bareName(name)] = true
	}
	asked := maps.Clone(missing)
	var removed []string
	lines := bufio.NewScanner(strings.NewReader(plan))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 2 {
			continue
		}
		other := bareName(fields[1])
		if fields[0] == step {
			delete(missing, other)
		}
		// With a purge, all that is removed is purged.
		if (fields[0] == "Remv" || fields[0] == "Purg") && !asked[other] {
			removed = append(removed, fields[1])
		}
	}
	if len(removed) > 0 {
		return wouldRemove(removed)
	}
	if len(missing) > 0 {
		return fmt.Errorf("apt has no package named %s to handle", strings.Join(slices.Sorted(maps.Keys(missing)), ", "))
	}
	_, err = output(root, "apt-get", options...)
	return err
}

// bareName returns the name of a package without its architecture.
func bareName(name string) string {
	bare, _, _ := strings.Cut(name, ":")
	return bare
}

func (apt) parts(root, name string) ([]string, error) {
	list, err := output(root, "dpkg-query", "--show", "--showformat", "${db:Status-Status}\t${Package}\t${source:Package}\t${Pre-Depends},${Depends}\n")
	if err != nil {
		return nil, err
	}
	sources, needs := map[string]string{}, map[string][]string{}
	for line := range strings.Lines(list) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != 4 || fields[0] != "installed" {
			continue
		}
		sources[fields[1]] = fields[2]
		// As in "a (>= 1), b:any | c".
		for _, need := range strings.FieldsFunc(fields[3], func(r rune) bool { return r == ',' || r == '|' }) {
			if words := strings.Fields(need); len(words) > 0 {
				needs[fields[1]] = append(needs[fields[1]], bareName(words[0]))
			}
		}
	}
	return partsOf(name, sources, needs), nil
}

func (apt) owners(root string) (map[string][]string, error) {
	list, err := output(root, "dpkg-query", "--show", "--showformat", "${Package}\n${db-fsys:Files}\n")
	if err != nil {
		return nil, err
	}
	owners, name := map[string][]string{}, ""
	for line := range strings.Lines(list) {
		line = strings.TrimSuffix(line, "\n")
		if path, ok := strings.CutPrefix(line, " "); !ok {
			name = line
		} else if surveyed(path) {
			owners[path] = append(owners[path], name)
		}
	}
	return owners, nil
}

func (apt) configuration(root string, names ...string) (map[string]fileStatus, error) {
	list, err := output(root, "dpkg-query", append([]string{"--show", "--showformat", "${Conffiles}\n"}, names...)...)
	if err != nil {
		return nil, err
	}
	status := map[string]fileStatus{}
	for line := range strings.Lines(list) {
		// The path, its MD5 sum, and maybe that a newer version has it no more.
		line = strings.TrimSpace(line)
		line = strings.TrimSuffix(strings.TrimSuffix(line, " obsolete"), " remove-on-upgrade")
		if at := strings.LastIndex(line, " "); at > 0 {
			status[line[:at]] = statusOf(root, line[:at], line[at+1:])
		}
	}
	return status, nil
}
