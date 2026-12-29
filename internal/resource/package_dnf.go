// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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

// The flags of rpm for a configuration file, and for one that may be missing.
const (
	configurationFlag = 1 << 0
	missingFlag       = 1 << 3
)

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

// allVersions returns the versions by name in lines that hold a name and a
// version.
func allVersions(list string) map[string]string {
	versions := map[string]string{}
	for line := range strings.Lines(list) {
		if fields := strings.Fields(line); len(fields) == 2 {
			versions[fields[0]] = fields[1]
		}
	}
	return versions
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

func (dnf) installed(root string) (map[string]string, error) {
	list, err := output(root, "rpm", "--query", "--all", "--queryformat", "%{NAME} %{EVR}\n")
	if err != nil {
		return nil, err
	}
	versions := allVersions(list)
	// These are the keys of the repositories.
	delete(versions, "gpg-pubkey")
	return versions, nil
}

func (dnf) files(root string, names ...string) ([]string, error) {
	list, err := output(root, "rpm", append([]string{"--query", "--queryformat", "[%{FILEFLAGS} %{FILENAMES}\n]"}, names...)...)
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

func (d dnf) remove(root string, purge bool, names ...string) error {
	// dnf would also remove what needs the packages.
	if _, err := output(root, "rpm", append([]string{"--erase", "--test"}, names...)...); err != nil {
		return fmt.Errorf("nothing was done: %w", err)
	}
	var before map[string]fs.FileInfo
	if purge {
		var err error
		if before, err = d.keptCopies(root, names); err != nil {
			return err
		}
	}
	if _, err := output(root, "dnf", append([]string{"--quiet", "--assumeyes", "--setopt=clean_requirements_on_remove=False", "remove"}, names...)...); err != nil {
		return err
	}
	return deleteNew(before)
}

// keptCopies returns where rpm keeps the configuration files that were changed when
// it removes packages, with the files that are already there, nil for none. Nothing
// makes rpm delete them, as a purge does elsewhere.
func (d dnf) keptCopies(root string, names []string) (map[string]fs.FileInfo, error) {
	configuration, err := d.configuration(root, names...)
	if err != nil {
		return nil, err
	}
	copies := map[string]fs.FileInfo{}
	for path := range configuration {
		path = filepath.Join(root, path) + ".rpmsave"
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		copies[path] = info
	}
	return copies, nil
}

// deleteNew deletes the files that are not the ones that were there before.
func deleteNew(before map[string]fs.FileInfo) error {
	var errs []error
	for path, old := range before {
		info, err := os.Lstat(path)
		if err == nil && (old == nil || !os.SameFile(old, info)) {
			err = os.Remove(path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (dnf) unneeded(root string) ([]string, error) {
	list, err := output(root, "dnf", "--quiet", "repoquery", "--unneeded", "--queryformat", "%{name}\n")
	return strings.Fields(list), err
}

func (dnf) parts(root, name string) ([]string, error) {
	list, err := output(root, "rpm", "--query", "--all", "--queryformat", "[%{=NAME}\t%{=SOURCERPM}\t%{REQUIRENAME}\n]")
	if err != nil {
		return nil, err
	}
	sources, needs := map[string]string{}, map[string][]string{}
	for line := range strings.Lines(list) {
		if fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t"); len(fields) == 3 {
			sources[fields[0]] = fields[1]
			needs[fields[0]] = append(needs[fields[0]], fields[2])
		}
	}
	return partsOf(name, sources, needs), nil
}

func (dnf) owners(root string) (map[string][]string, error) {
	list, err := output(root, "rpm", "--query", "--all", "--queryformat", "[%{=NAME} %{FILENAMES}\n]")
	return ownersIn(list), err
}

func (dnf) configuration(root string, names ...string) (map[string]fileStatus, error) {
	list, err := output(root, "rpm", append([]string{"--query", "--queryformat", "[%{FILEFLAGS} %{FILEDIGESTS} %{FILENAMES}\n]"}, names...)...)
	if err != nil {
		return nil, err
	}
	status := map[string]fileStatus{}
	for line := range strings.Lines(list) {
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), " ", 3)
		flags, err := strconv.Atoi(fields[0])
		if err != nil || len(fields) != 3 {
			return nil, fmt.Errorf("rpm gave an unexpected list of files: %q", line)
		}
		if flags&configurationFlag == 0 {
			continue
		}
		found := statusOf(root, fields[2], fields[1])
		if found == missing && flags&(ghost|missingFlag) != 0 {
			found = unchanged
		}
		status[fields[2]] = found
	}
	return status, nil
}
