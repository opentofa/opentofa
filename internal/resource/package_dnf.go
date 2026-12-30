// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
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

func (d dnf) install(root, name, version string) error {
	wanted, err := d.find(root, name, version)
	if err != nil {
		return err
	}
	u := &unfinished{Name: name, Version: version}
	if err := d.transaction(root, u, wanted); err != nil {
		return u.failed(root, err, d.instances)
	}
	return u.done(root)
}

// find returns how dnf names a package that it can install.
func (dnf) find(root, name, version string) (string, error) {
	if err := updateLists(root, "dnf", "--quiet", "--refresh", "makecache"); err != nil {
		return "", err
	}
	// dnf would also take a group or what another package provides.
	list, err := output(root, "dnf", "--quiet", "repoquery", "--queryformat", "%{name} %{evr}\n", name)
	if err != nil {
		return "", err
	}
	versions := versionsOf(list, name)
	if len(versions) == 0 {
		return "", fmt.Errorf("dnf has no package named %s", name)
	}
	if version == "" {
		return name, nil
	}
	if !slices.Contains(versions, version) {
		return "", fmt.Errorf("dnf has no version %s of %s, but %s", version, name, strings.Join(slices.Compact(versions), ", "))
	}
	return name + "-" + version, nil
}

// transaction installs packages, once it is noted what it changes.
func (d dnf) transaction(root string, u *unfinished, wanted ...string) error {
	plan, err := output(root, "dnf", append([]string{"--assumeno", "install"}, wanted...)...)
	// Not going on is a failure for dnf.
	if err != nil && !strings.Contains(plan+err.Error(), "Operation aborted") {
		return err
	}
	if replaced := replacedPackages(plan); len(replaced) > 0 {
		return wouldRemove(replaced)
	}
	installed, err := d.instances(root)
	if err != nil {
		return err
	}
	if u.Before == nil {
		u.Before = map[string][]string{}
	}
	for _, name := range append(plannedPackages(plan), u.Name) {
		if _, known := u.Before[name]; !known {
			u.Before[name] = installed[name]
		}
	}
	if err := u.save(root); err != nil {
		return err
	}
	_, err = output(root, "dnf", append([]string{"--quiet", "--assumeyes", "install"}, wanted...)...)
	return err
}

// plannedPackages returns the names in the lines of a transaction shown by dnf: a line
// for each package starts with one space, and what is about it with more.
func plannedPackages(plan string) []string {
	var names []string
	for line := range strings.Lines(plan) {
		if len(line) > 1 && line[0] == ' ' && line[1] != ' ' {
			if name := strings.Fields(line)[0]; name != "Package" { // The title of the table.
				names = append(names, name)
			}
		}
	}
	return names
}

// instances returns all that is installed of each package, as rpm names it.
func (dnf) instances(root string) (map[string][]string, error) {
	list, err := output(root, "rpm", "--query", "--all", "--queryformat", "%{NAME} %{NVRA}\n")
	if err != nil {
		return nil, err
	}
	instances := map[string][]string{}
	for line := range strings.Lines(list) {
		if fields := strings.Fields(line); len(fields) == 2 {
			instances[fields[0]] = append(instances[fields[0]], fields[1])
		}
	}
	return instances, nil
}

// resume installs again what an interrupted installation brought. Rpm may have it as
// installed although its files are empty, as after a power cut, and its scripts did not
// all run: it first forgets it, without touching a file, so that the scripts run as they
// do for a new package, or for a new version when the former one is still there.
func (d dnf) resume(root string, u *unfinished) error {
	wanted, err := d.find(root, u.Name, u.Version)
	if err != nil {
		return err
	}
	installed, err := d.instances(root)
	if err != nil {
		return err
	}
	var forgotten, names, again []string
	for _, name := range slices.Sorted(maps.Keys(u.Before)) {
		before := u.Before[name]
		isFormer := func(one string) bool { return slices.Contains(before, one) }
		brought := slices.DeleteFunc(slices.Clone(installed[name]), isFormer)
		switch {
		case len(brought) == 0:
		case len(before) == 0 || slices.ContainsFunc(installed[name], isFormer):
			forgotten, names = append(forgotten, brought...), append(names, name)
		default:
			// The former version is gone: forgetting this one would lose the package.
			again = append(again, brought...)
		}
	}
	if len(forgotten) > 0 {
		if _, err := output(root, "rpm", append([]string{"--erase", "--justdb", "--nodeps", "--noscripts", "--notriggers"}, forgotten...)...); err != nil {
			return err
		}
	}
	if len(again) > 0 {
		if _, err := output(root, "dnf", append([]string{"--quiet", "--assumeyes", "reinstall"}, again...)...); err != nil {
			return fmt.Errorf("%w\nWhen the repositories no longer have these versions, install others with dnf upgrade: %s", err, strings.Join(again, ", "))
		}
	}
	if err := d.transaction(root, u, wanted); err != nil {
		return err
	}
	// The package may no longer need all that it brought, whose files are there.
	if installed, err = d.instances(root); err != nil {
		return err
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		return slices.ContainsFunc(installed[name], func(one string) bool { return !slices.Contains(u.Before[name], one) })
	})
	if len(names) > 0 {
		if err := d.transaction(root, u, names...); err != nil {
			return err
		}
	}
	return completeConfiguration(root, d, u.fresh(), ".rpmnew")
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
	return deleteNew(root, before)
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
		path += ".rpmsave"
		info, err := lstat(root, path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		copies[path] = info
	}
	return copies, nil
}

// deleteNew deletes the files that are not the ones that were there before.
func deleteNew(root string, before map[string]fs.FileInfo) error {
	var errs []error
	for path, old := range before {
		info, err := lstat(root, path)
		if err == nil && (old == nil || !os.SameFile(old, info)) {
			err = File{}.Delete(root, path)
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
