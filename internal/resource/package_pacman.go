// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
func (p pacman) install(root, name, version string) error {
	u := &unfinished{Name: name, Version: version}
	if err := p.transaction(root, u); err != nil {
		return u.failed(root, err, p.instances)
	}
	return u.done(root)
}

func (p pacman) instances(root string) (map[string][]string, error) {
	installed, err := p.installed(root)
	instances := map[string][]string{}
	for name, version := range installed {
		instances[name] = []string{version}
	}
	return instances, err
}

// find returns the versions of what the installation of packages changes.
func (pacman) find(root string, u *unfinished, others ...string) (map[string]string, error) {
	list, err := output(root, "pacman", append([]string{"--print", "--print-format", "%n %v", "--sync", "--noconfirm", u.Name}, others...)...)
	if err != nil {
		return nil, outdated(err)
	}
	// pacman would also take a group or what another package provides.
	versions := versionsOf(list, u.Name)
	if len(versions) == 0 {
		return nil, fmt.Errorf("pacman has no package named %s", u.Name)
	}
	if u.Version != "" && versions[0] != u.Version {
		return nil, fmt.Errorf("pacman only has the version %s of %s", versions[0], u.Name)
	}
	return allVersions(list), nil
}

// transaction installs the package of an installation, and others, once it is noted what
// it changes.
func (p pacman) transaction(root string, u *unfinished, others ...string) error {
	changed, err := p.find(root, u, others...)
	if err != nil {
		return err
	}
	if err := p.note(root, u, changed); err != nil {
		return err
	}
	// It refuses by itself to remove a package that is in conflict.
	run := append([]string{"--quiet", "--noprogressbar", "--sync", "--noconfirm", u.Name}, others...)
	_, err = output(root, "pacman", run...)
	if err != nil && strings.Contains(err.Error(), "invalid or corrupted package") {
		// It was not entirely on the disk. Pacman removed it, and gets it again.
		_, err = output(root, "pacman", run...)
	}
	if err != nil && onlyLeft(err.Error(), u.Unpacked) {
		_, err = output(root, "pacman", append(run, "--overwrite", "*")...)
	}
	return outdated(err)
}

// note keeps what an installation changes, with what was there before.
func (p pacman) note(root string, u *unfinished, changed map[string]string) error {
	installed, err := p.installed(root)
	if err != nil {
		return err
	}
	explicit, err := p.names(root, "--explicit")
	if err != nil {
		return err
	}
	if u.Before == nil {
		u.Before = map[string][]string{}
	}
	for _, name := range append(slices.Sorted(maps.Keys(changed)), u.Name) {
		if _, known := u.Before[name]; known {
			continue
		}
		u.Before[name] = nil
		if installed[name] == "" {
			continue
		}
		u.Before[name] = []string{installed[name]}
		if slices.Contains(explicit, name) {
			u.Explicit = append(u.Explicit, name)
		}
	}
	return u.save(root)
}

// conflict is a file that pacman finds where a package has one, and the package that has
// it already, if any.
var conflict = regexp.MustCompile(`(?m)^(?:error: )?(\S+): .+ exists in filesystem( \(owned by .*\))?$`)

// onlyLeft tells whether an error of pacman is only about files that an interrupted
// installation unpacked: they are those of a package that it brought, and of no other
// one. Nothing was there when it started, or pacman would have refused it.
func onlyLeft(text string, unpacked []string) bool {
	found := conflict.FindAllStringSubmatch(text, -1)
	return len(found) > 0 && strings.Count(text, " exists in ") == len(found) && !slices.ContainsFunc(found, func(one []string) bool {
		return one[2] != "" || !slices.Contains(unpacked, one[1])
	})
}

// resume installs again what an interrupted installation brought. Pacman may have it as
// installed although it is half unpacked, or its scripts did not all run: it first
// forgets it, without touching a file, so that they run as for a new package.
func (p pacman) resume(root string, u *unfinished) error {
	if err := unlockPacman(root, u); err != nil {
		return err
	}
	installed, err := p.installed(root)
	if err != nil {
		return err
	}
	if err := p.offers(root, u); err != nil {
		return err
	}
	var forgotten, others []string
	for _, name := range slices.Sorted(maps.Keys(u.Before)) {
		before, now := u.Before[name], installed[name]
		if now != "" && slices.Contains(before, now) {
			continue
		}
		// A package that was there and is complete is installed again as a new version.
		if len(before) == 0 || now == "" || !p.isWhole(root, name, now) {
			if now != "" {
				forgotten = append(forgotten, name)
			}
		}
		if len(before) > 0 && name != u.Name {
			others = append(others, name)
		}
	}
	if len(forgotten) > 0 {
		// This one may be interrupted too, and pacman would not know them any more.
		u.Unpacked = slices.Compact(slices.Sorted(slices.Values(append(u.Unpacked, forgotten...))))
		if err := u.save(root); err != nil {
			return err
		}
		if _, err := output(root, "pacman", append([]string{"--remove", "--dbonly", "--noscriptlet", "--nodeps", "--nodeps", "--noconfirm", "--noprogressbar"}, forgotten...)...); err != nil {
			return err
		}
	}
	if err := p.transaction(root, u, others...); err != nil {
		return err
	}
	// The package may no longer need all that it brought, whose files are there.
	if installed, err = p.installed(root); err != nil {
		return err
	}
	left := slices.DeleteFunc(slices.Clone(u.Unpacked), func(name string) bool { return installed[name] != "" })
	if len(left) > 0 {
		if err := p.transaction(root, u, left...); err != nil {
			return err
		}
	}
	isAsked := func(name string) bool { return slices.Contains(u.Explicit, name) }
	if needed := slices.DeleteFunc(append(others, left...), isAsked); len(needed) > 0 {
		if _, err := output(root, "pacman", append([]string{"--database", "--asdeps"}, needed...)...); err != nil {
			return err
		}
	}
	return completeConfiguration(root, p, u.fresh(), ".pacnew")
}

// offers fails when an interrupted installation cannot be done again, before anything is
// forgotten. Pacman does not tell what it would do of a package that it has half unpacked.
func (pacman) offers(root string, u *unfinished) error {
	list, err := output(root, "pacman", "--sync", "--info", u.Name)
	if err != nil {
		return err
	}
	for line := range strings.Lines(list) {
		if title, version, _ := strings.Cut(line, ":"); strings.TrimSpace(title) == "Version" {
			if version = strings.TrimSpace(version); u.Version != "" && u.Version != version {
				return fmt.Errorf("pacman only has the version %s of %s", version, u.Name)
			}
			return nil
		}
	}
	return fmt.Errorf("pacman has no package named %s", u.Name)
}

// isWhole tells whether pacman has all that it notes about an installed package, which it
// writes once the package is unpacked.
func (pacman) isWhole(root, name, version string) bool {
	info, err := os.Stat(filepath.Join(root, pacmanData, "local", name+"-"+version, "desc"))
	return err == nil && info.Size() > 0
}

func outdated(err error) error {
	if err == nil {
		return nil
	}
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

func (p pacman) unneeded(root string) ([]string, error) {
	return p.names(root, "--deps", "--unrequired")
}

// names returns the names of the installed packages that some options choose.
func (pacman) names(root string, options ...string) ([]string, error) {
	list, err := output(root, "pacman", append([]string{"--query", "--quiet"}, options...)...)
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
