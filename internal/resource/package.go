// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// Package is a package of the distribution of the machine. Its content is the list
// of its files, as found on the machine.
type Package struct{}

var (
	validPackage = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]*[A-Za-z0-9+._](:[a-z0-9-]+)?$`)
	validVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+:~^_-]*$`)
)

// purgeOnDelete is the option of a package to leave nothing of its configuration
// once it is not declared.
const purgeOnDelete = "purge_on_delete"

// Key returns the attribute that identifies a package.
func (Package) Key() string { return "name" }

// Arguments returns the arguments of a package.
func (Package) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			if !validPackage.MatchString(value) {
				return "This is not the name of a package."
			}
			return ""
		}},
		"version": {Check: func(value string) string {
			if !validVersion.MatchString(value) {
				return "This is not the version of a package."
			}
			return ""
		}},
		purgeOnDelete: {Option: true, Check: checkBoolean},
	}
}

// Object returns the package that the arguments describe. Any version
// satisfies a package without version.
func (Package) Object(arguments map[string]string) *Object {
	object := declared(arguments)
	delete(object.Attributes, purgeOnDelete)
	if arguments[purgeOnDelete] == "true" {
		object.Options = map[string]string{purgeOnDelete: "true"}
	}
	return object
}

// Purges tells whether the options of an object ask to also delete what its
// deletion would leave.
func Purges(typeName string, options map[string]string) bool {
	return typeName == "package" && options[purgeOnDelete] == "true"
}

// packageManager installs the packages of a family of distributions.
type packageManager interface {
	// self is the package of the manager. It is installed where the manager
	// is the one of the machine, and not only a tool.
	self() string
	// version returns the version of an installed package, empty when it is
	// not installed. The error is exec.ErrNotFound without the manager.
	version(root, name string) (string, error)
	// installed returns the versions of all the installed packages.
	installed(root string) (map[string]string, error)
	// files returns the paths of the files of installed packages.
	files(root string, names ...string) ([]string, error)
	// install installs a package, in a version when it is not empty.
	install(root, name, version string) error
	// remove removes packages, and no other one. A purge leaves nothing of their
	// configuration.
	remove(root string, purge bool, names ...string) error
	// unneeded returns the packages that were installed for others that no
	// longer need them.
	unneeded(root string) ([]string, error)
	// parts returns the packages made from the same source as another one, and
	// that it needs, directly or not.
	parts(root, name string) ([]string, error)
	// owners returns the packages that have each surveyed path.
	owners(root string) (map[string][]string, error)
	// configuration returns what became of the configuration files of packages.
	configuration(root string, names ...string) (map[string]fileStatus, error)
}

var packageManagers = []packageManager{apt{}, dnf{}, pacman{}}

// managerOf returns the package manager of a machine.
func managerOf(root string) (packageManager, error) {
	for _, manager := range packageManagers {
		version, err := manager.version(root, manager.self())
		if errors.Is(err, exec.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if version != "" {
			return manager, nil
		}
	}
	return nil, errors.New("this machine has neither dpkg, rpm nor pacman: its packages cannot be managed")
}

// Read returns the package with a name, nil when it is not installed.
func (p Package) Read(root, name string) (*Object, error) { return p.ReadWith(root, name, nil) }

// ReadWith also describes the files of the packages that came with it.
func (Package) ReadWith(root, name string, brought []string) (*Object, error) {
	manager, err := managerOf(root)
	if err != nil {
		return nil, err
	}
	version, err := manager.version(root, name)
	if err != nil || version == "" {
		return nil, err
	}
	if u, err := unfinishedWith(root, name); err != nil || u != nil {
		return nil, err
	}
	object := &Object{Attributes: map[string]string{"name": name, "version": version}}
	if len(brought) > 0 {
		installed, err := manager.installed(root)
		if err != nil {
			return nil, err
		}
		object.Brought = only(installed, brought)
	}
	paths, err := manager.files(root, append(slices.Sorted(maps.Keys(object.Brought)), name)...)
	if err != nil {
		return nil, err
	}
	object.Content = manifest(root, paths)
	return object, nil
}

// ownersIn returns the packages that have each surveyed path, in lines that hold
// a name and a path.
func ownersIn(list string) map[string][]string {
	owners := map[string][]string{}
	for line := range strings.Lines(list) {
		name, path, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		// The directories may end with a slash.
		if path = strings.TrimSuffix(path, "/"); surveyed(path) {
			owners[path] = append(owners[path], name)
		}
	}
	return owners
}

// only returns the packages of a list that are installed.
func only(installed map[string]string, names []string) map[string]string {
	kept := map[string]string{}
	for _, name := range names {
		if version, ok := installed[name]; ok {
			kept[name] = version
		}
	}
	return kept
}

// Installed returns the versions of all the packages of a machine.
func (Package) Installed(root string) (map[string]string, error) {
	manager, err := managerOf(root)
	if err != nil {
		return nil, err
	}
	versions, err := manager.installed(root)
	if err != nil {
		return nil, err
	}
	return versions, asBefore(root, versions)
}

// Prune removes the packages of a list that were installed for others, once
// nothing needs them, and returns those that are still installed. The options are
// those of the package that they came with.
func (Package) Prune(root string, brought []string, options map[string]string) (map[string]string, error) {
	manager, err := managerOf(root)
	if err != nil {
		return nil, err
	}
	for {
		installed, err := manager.installed(root)
		if err != nil {
			return nil, err
		}
		left := only(installed, brought)
		unneeded, err := manager.unneeded(root)
		if err != nil {
			return left, err
		}
		removed := slices.Sorted(maps.Keys(only(left, unneeded)))
		if len(removed) == 0 {
			return left, nil
		}
		// Some may only be needed by those.
		if err := manager.remove(root, Purges("package", options), removed...); err != nil {
			return left, err
		}
	}
}

// manifest describes the files of a package, one per line: the SHA-256 sum, the
// permissions and the path. Another word replaces the sum of what is not a
// file that can be read.
func manifest(root string, paths []string) []byte {
	slices.Sort(paths)
	// Its bytes are not nil, also for a package without files.
	text := bytes.NewBuffer([]byte{})
	for _, path := range slices.Compact(paths) {
		target := filepath.Join(root, path)
		info, err := os.Lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(text, "missing - %s\n", path)
		case err != nil:
			fmt.Fprintf(text, "unreadable - %s\n", path)
		case info.Mode()&fs.ModeSymlink != 0:
			link, _ := os.Readlink(target)
			sum := sha256.Sum256([]byte(link))
			fmt.Fprintf(text, "link:%s - %s\n", hex.EncodeToString(sum[:]), path)
		case info.Mode().IsRegular():
			sum, err := digestFile(target)
			if err != nil {
				sum = "unreadable"
			}
			fmt.Fprintf(text, "%s %s %s\n", sum, octal(info.Mode()), path)
		}
	}
	return text.Bytes()
}

func digestFile(path string) (sum string, err error) {
	file, err := stillRegular(os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0))
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// WithoutFiles removes the files that are managed on their own from the
// content of a package.
func WithoutFiles(content []byte, managed map[string]bool) []byte {
	kept := []byte{}
	for line := range bytes.Lines(content) {
		fields := strings.SplitN(strings.TrimSuffix(string(line), "\n"), " ", 3)
		if len(fields) < 3 || !managed[fields[2]] {
			kept = append(kept, line...)
		}
	}
	return kept
}

// Write installs a package, or changes its version.
func (Package) Write(root string, object *Object) error {
	manager, err := managerOf(root)
	if err != nil {
		return err
	}
	name, version := object.Attributes["name"], object.Attributes["version"]
	if manager, ok := manager.(resumer); ok {
		resumed, err := resumeWith(root, manager, name, version)
		if err != nil {
			return err
		}
		if resumed {
			if found, err := manager.version(root, name); err != nil || found != "" && (version == "" || found == version) {
				return err
			}
		}
	}
	return manager.install(root, name, version)
}

// Removable tells that a package that was already installed is kept: the
// machine may need it.
func (Package) Removable(adopted bool) bool { return !adopted }

// CanDelete is always true: the options only tell how to remove a package.
func (Package) CanDelete(map[string]string) bool { return true }

// Delete removes a package. Its configuration files may stay: the package
// manager decides.
func (p Package) Delete(root, name string) error { return p.DeleteWith(root, name, nil) }

// DeleteWith removes a package, or purges it.
func (Package) DeleteWith(root, name string, options map[string]string) error {
	manager, err := managerOf(root)
	if err != nil {
		return err
	}
	return manager.remove(root, Purges("package", options), name)
}

func wouldRemove(names []string) error {
	return fmt.Errorf("this would also remove %s: nothing was done", strings.Join(names, ", "))
}

var updated = struct {
	sync.Mutex
	roots map[string]bool
}{roots: map[string]bool{}}

// updateLists updates the lists of packages with a command, once for each run.
func updateLists(root, name string, arguments ...string) error {
	updated.Lock()
	defer updated.Unlock()
	if updated.roots[root] {
		return nil
	}
	if _, err := output(root, name, arguments...); err != nil {
		return err
	}
	updated.roots[root] = true
	return nil
}
