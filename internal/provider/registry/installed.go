// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"

	"github.com/opentofa/opentofa/internal/logging"
)

// ThisPlatform is the one of this computer.
var ThisPlatform = Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}

// Installed finds the providers of a configuration that are installed, without
// any network. It is not for several goroutines at once.
type Installed struct {
	dir   string
	locks Locks
	// checked holds the programs, once their hash is checked.
	checked map[installedProgram]string
}

type installedProgram struct {
	address  Address
	platform Platform
}

// NewInstalled returns the providers of the configuration of a directory.
func NewInstalled(dir string) *Installed {
	return &Installed{dir: dir, checked: map[installedProgram]string{}}
}

// NewInstalledAs returns the providers of a configuration whose versions are
// already known.
func NewInstalledAs(locks Locks) *Installed {
	if locks == nil {
		locks = Locks{}
	}
	return &Installed{locks: locks, checked: map[installedProgram]string{}}
}

// Locks returns the versions of the providers, nil when none was asked for.
func (i *Installed) Locks() Locks { return i.locks }

// Program returns the path of the program of a provider for this computer, whose
// files are those that the lock file tells.
func (i *Installed) Program(address Address, constraint Constraint) (string, error) {
	return i.ProgramFor(address, constraint, ThisPlatform)
}

// ProgramFor returns the path of the program of a provider for a platform.
func (i *Installed) ProgramFor(address Address, constraint Constraint, platform Platform) (string, error) {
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
	wanted, command, where := installedProgram{address, platform}, "tofa init", "on this computer"
	if platform != ThisPlatform {
		command, where = "tofa init -platform="+platform.String(), "for "+platform.String()
	}
	if program, ok := i.checked[wanted]; ok {
		return program, nil
	}
	cache, err := CacheDir(Providers)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(versionDir(cache, address, lock.Version), platform.String())
	hash, err := HashPackage(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s %s is not installed %s: run %s", address.Short(), lock.Version, where, command)
	}
	if err != nil {
		return "", err
	}
	if !lock.Has(hash) {
		return "", fmt.Errorf("%s is not what %s tells: it was changed, or %s does not know this platform yet. Run %s, which checks it again", dir, LockFile, LockFile, command)
	}
	program, err := findProgram(dir, address.programs())
	if err != nil {
		return "", err
	}
	logging.Debug("provider checked", "provider", address.Short(), "version", lock.Version, "platform", platform.String(), "program", program)
	i.checked[wanted] = program
	return program, nil
}
