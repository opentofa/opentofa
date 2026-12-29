// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
)

// ThisPlatform is the one of this computer.
var ThisPlatform = Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}

// Installed finds the providers of a configuration that are installed, without
// any network. It is not for several goroutines at once.
type Installed struct {
	dir   string
	locks Locks
	// checked holds the programs by address, once their hash is checked.
	checked map[Address]string
}

// NewInstalled returns the providers of the configuration of a directory.
func NewInstalled(dir string) *Installed {
	return &Installed{dir: dir, checked: map[Address]string{}}
}

// NewInstalledAs returns the providers of a configuration whose versions are
// already known.
func NewInstalledAs(locks Locks) *Installed {
	if locks == nil {
		locks = Locks{}
	}
	return &Installed{locks: locks, checked: map[Address]string{}}
}

// Locks returns the versions of the providers, nil when none was asked for.
func (i *Installed) Locks() Locks { return i.locks }

// Program returns the path of the program of a provider, whose files are those
// that the lock file tells.
func (i *Installed) Program(address Address, constraint Constraint) (string, error) {
	if i.locks == nil {
		locks, err := ReadLocks(i.dir)
		if err != nil {
			return "", err
		}
		i.locks = locks
	}
	lock, ok := i.locks[address.String()]
	if !ok {
		return "", fmt.Errorf("%s is not installed: run tofa init", address.Short())
	}
	if !constraint.Allows(lock.Version) {
		return "", fmt.Errorf("the version %s of %s does not fit %s: run tofa init -upgrade", lock.Version, LockFile, constraint)
	}
	if program, ok := i.checked[address]; ok {
		return program, nil
	}
	cache, err := CacheDir(Providers)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(versionDir(cache, address, lock.Version), ThisPlatform.String())
	hash, err := HashPackage(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s %s is not installed on this computer: run tofa init", address.Short(), lock.Version)
	}
	if err != nil {
		return "", err
	}
	if !lock.Has(hash) {
		return "", fmt.Errorf("%s is not what %s tells: it was changed, or %s does not know this platform yet. Run tofa init, which checks it again", dir, LockFile, LockFile)
	}
	program, err := findProgram(dir, address.program())
	if err != nil {
		return "", err
	}
	i.checked[address] = program
	return program, nil
}
