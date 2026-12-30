// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
)

// unfinishedInstalls is where an installation is noted before it starts, and until all
// that it wrote is on the disk. One that is still there was interrupted.
var unfinishedInstalls = "/var/lib/tofa/packages"

// writeDisks has all that was written go to the disks. The tests do not wait for them.
var writeDisks = syscall.Sync

// unfinished is an installation that started. Neither rpm nor pacman tell that one was
// interrupted: for them, a package is installed before its scripts run and before its
// files are on the disk, and pacman also gives the version of a half unpacked one.
type unfinished struct {
	// Name and Version are what was asked.
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	// Before holds what was installed of each package that it changes.
	Before map[string][]string `json:"before"`
	// Explicit are those of them that somebody had asked for, for pacman.
	Explicit []string `json:"explicit,omitempty"`
	// Unpacked are those that it began to unpack, for pacman.
	Unpacked []string `json:"unpacked,omitempty"`
}

// resumer is a package manager that does not end by itself what was interrupted.
type resumer interface {
	packageManager
	// resume ends an installation.
	resume(root string, u *unfinished) error
}

func (u *unfinished) path() string { return filepath.Join(unfinishedInstalls, u.Name+".json") }

// save notes the installation, in such a way that a power cut does not lose it.
func (u *unfinished) save(root string) error {
	text, err := json.Marshal(u)
	if err != nil {
		return err
	}
	directory := filepath.Join(root, unfinishedInstalls)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	if err := writeSystemFile(root, u.path(), string(text)+"\n"); err != nil {
		return err
	}
	for range 3 {
		if err := syncDirectory(directory); err != nil {
			return err
		}
		directory = filepath.Dir(directory)
	}
	return nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

// done forgets the installation. The package managers do not wait for the disk.
func (u *unfinished) done(root string) error {
	writeDisks()
	return u.forget(root)
}

// forget removes the note, also from the disk: the package would not be installed for
// whoever reads it after a power cut.
func (u *unfinished) forget(root string) error {
	return errors.Join(File{}.Delete(root, u.path()), syncDirectory(filepath.Join(root, unfinishedInstalls)))
}

// failed forgets an installation that its package manager refused without changing
// anything, and returns why it did. One that was stopped, or that failed on the way,
// stays noted.
func (u *unfinished) failed(root string, err error, instances func(string) (map[string][]string, error)) error {
	var exit *exec.ExitError
	if u.Before == nil || !errors.As(err, &exit) || !exit.Exited() {
		return err
	}
	installed, unknown := instances(root)
	if unknown != nil {
		return errors.Join(err, unknown)
	}
	for name, before := range u.Before {
		if !slices.Equal(installed[name], before) {
			return err
		}
	}
	return errors.Join(err, u.forget(root))
}

// allUnfinished returns the installations that were interrupted.
func allUnfinished(root string) ([]*unfinished, error) {
	entries, err := os.ReadDir(filepath.Join(root, unfinishedInstalls))
	if err != nil {
		return nil, ignoreMissing(err)
	}
	var list []*unfinished
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(root, unfinishedInstalls, entry.Name())
		text, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		u := &unfinished{}
		if err == nil {
			err = json.Unmarshal(text, u)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		list = append(list, u)
	}
	return list, nil
}

// unfinishedWith returns an interrupted installation that changes a package, nil when
// there is none.
func unfinishedWith(root, name string) (*unfinished, error) {
	list, err := allUnfinished(root)
	for _, u := range list {
		if _, ok := u.Before[name]; ok {
			return u, err
		}
	}
	return nil, err
}

// resumeWith ends the interrupted installations that change a package, whose wanted
// version may be another one since.
func resumeWith(root string, manager resumer, name, version string) (resumed bool, err error) {
	for {
		u, err := unfinishedWith(root, name)
		if err != nil || u == nil {
			return resumed, err
		}
		if u.Name == name {
			u.Version = version
		}
		if err := manager.resume(root, u); err != nil {
			return resumed, fmt.Errorf("the installation of %s was interrupted, and could not be ended: %w", u.Name, err)
		}
		if err := u.done(root); err != nil {
			return resumed, err
		}
		resumed = true
	}
}

// asBefore gives, in the versions of all the packages, those that were there before the
// interrupted installations: what they bring only counts once they are ended.
func asBefore(root string, versions map[string]string) error {
	list, err := allUnfinished(root)
	for _, u := range list {
		for name, before := range u.Before {
			if len(before) == 0 {
				delete(versions, name)
			} else if versions[name] == "" {
				versions[name] = before[0]
			}
		}
	}
	return err
}

// fresh returns the packages that were not there before the installation, sorted.
func (u *unfinished) fresh() []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(u.Before)) {
		if len(u.Before[name]) == 0 {
			names = append(names, name)
		}
	}
	return names
}

// completeConfiguration puts the configuration files of a package in place of those that
// were cut short. The package manager takes these for changed ones, and puts its own
// next to them, under a name that ends with a suffix.
func completeConfiguration(root string, manager packageManager, names []string, suffix string) error {
	installed, err := manager.installed(root)
	if err != nil {
		return err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return installed[name] == "" })
	if len(names) == 0 {
		return nil
	}
	files, err := manager.configuration(root, names...)
	if err != nil {
		return err
	}
	for path := range files {
		if err := completeFile(root, path, suffix); err != nil {
			return err
		}
	}
	return nil
}

func completeFile(root, path, suffix string) error {
	directory, name, err := place(root, path)
	if err != nil {
		return ignoreMissing(err)
	}
	defer func() { _ = directory.Close() }()
	var texts [2][]byte
	for i, one := range []string{name, name + suffix} {
		// Only the content of a file can be cut short: a package may also have links there.
		if info, err := directory.Lstat(one); err != nil || !info.Mode().IsRegular() {
			return ignoreMissing(err)
		}
		file, err := openRegular(directory, one, filepath.Join(root, path))
		if err != nil || file == nil {
			return err
		}
		texts[i], err = io.ReadAll(file)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	if len(texts[0]) < len(texts[1]) && bytes.HasPrefix(texts[1], texts[0]) {
		return directory.Rename(name+suffix, name)
	}
	return nil
}
