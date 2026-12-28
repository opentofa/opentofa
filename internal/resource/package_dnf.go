// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// dnf manages the packages of Red Hat Enterprise Linux, Fedora and their
// derivatives.
type dnf struct{}

// ghost is the flag of rpm for a file that a package owns without bringing it,
// such as a log.
const ghost = 1 << 6

func (dnf) self() string { return "rpm" }

func (dnf) version(root, name string) (string, error) {
	list, err := output(root, "rpm", "--query", "--queryformat", "%{NAME} %{EVR}\n", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// rpm also accepts a name with a version. Several versions of a kernel can
	// be installed: the last one is the newest.
	versions := versionsOf(list, name)
	if len(versions) == 0 {
		return "", nil
	}
	return versions[len(versions)-1], nil
}

// versionsOf returns the versions of a package in lines that hold a name and a
// version.
func versionsOf(list, name string) []string {
	var versions []string
	for line := range strings.Lines(list) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == name {
			versions = append(versions, fields[1])
		}
	}
	return versions
}

func (dnf) files(root, name string) ([]string, error) {
	list, err := output(root, "rpm", "--query", "--queryformat", "[%{FILEFLAGS} %{FILENAMES}\n]", name)
	if err != nil {
		return nil, err
	}
	var paths []string
	for line := range strings.Lines(list) {
		text, path, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		flags, err := strconv.Atoi(text)
		if err != nil {
			return nil, fmt.Errorf("rpm gave an unexpected list of files: %q", line)
		}
		if flags&ghost == 0 {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func (dnf) install(root, name, version string) error {
	if err := updateLists(root, "dnf", "--quiet", "--refresh", "makecache"); err != nil {
		return err
	}
	// dnf would also take a group or what another package provides.
	list, err := output(root, "dnf", "--quiet", "repoquery", "--queryformat", "%{name} %{evr}\n", name)
	if err != nil {
		return err
	}
	versions := versionsOf(list, name)
	if len(versions) == 0 {
		return fmt.Errorf("dnf has no package named %s", name)
	}
	wanted := name
	if version != "" {
		if !slices.Contains(versions, version) {
			return fmt.Errorf("dnf has no version %s of %s, but %s", version, name, strings.Join(slices.Compact(versions), ", "))
		}
		wanted += "-" + version
	}
	plan, err := output(root, "dnf", "--assumeno", "install", wanted)
	// Not going on is a failure for dnf.
	if err != nil && !strings.Contains(plan+err.Error(), "Operation aborted") {
		return err
	}
	if replaced := replacedPackages(plan); len(replaced) > 0 {
		return wouldRemove(replaced)
	}
	_, err = output(root, "dnf", "--quiet", "--assumeyes", "install", wanted)
	return err
}

// replacedPackages returns the packages that a transaction shown by dnf
// removes because another one replaces them.
func replacedPackages(plan string) []string {
	changed := map[string]bool{}
	var replaced []string
	for line := range strings.Lines(plan) {
		fields := strings.Fields(line)
		switch {
		case len(fields) > 1 && fields[0] == "replacing":
			replaced = append(replaced, fields[1])
		case len(fields) > 0 && strings.HasPrefix(line, " "):
			changed[fields[0]] = true
		}
	}
	// Some versions of dnf also tell that a package replaces its old version.
	return slices.DeleteFunc(replaced, func(name string) bool {
		bare := name
		if dot := strings.LastIndex(name, "."); dot > 0 {
			bare = name[:dot]
		}
		return changed[name] || changed[bare]
	})
}

func (dnf) remove(root, name string) error {
	// dnf would also remove what needs the package.
	if _, err := output(root, "rpm", "--erase", "--test", name); err != nil {
		return fmt.Errorf("nothing was done: %w", err)
	}
	_, err := output(root, "dnf", "--quiet", "--assumeyes", "--setopt=clean_requirements_on_remove=False", "remove", name)
	return err
}
