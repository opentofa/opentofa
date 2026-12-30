// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Where pacman keeps what it installed and its lock, and where the kernel shows the
// processes. The tests use others.
var (
	pacmanData = "/var/lib/pacman"
	processes  = "/proc"
)

// firstNamespace is the one where all the processes of a machine are seen.
const firstNamespace = "pid:[4026531836]"

// unlockPacman removes the lock that an interrupted installation left. Pacman makes it
// without any permission, and keeps it open as long as it runs: it is only removed when
// it looks so, when it came after the start of the installation, and when no process of
// the machine has it open. Otherwise it stays, and pacman tells what to do.
func unlockPacman(root string, u *unfinished) error {
	if root != "/" {
		return nil
	}
	path := filepath.Join(pacmanData, "db.lck")
	lock, err := os.Lstat(path)
	if err != nil {
		return ignoreMissing(err)
	}
	started, err := os.Stat(u.path())
	if err != nil {
		return err
	}
	if lock.Mode() != 0 || lock.Size() != 0 || lock.ModTime().Before(started.ModTime()) {
		return nil
	}
	holder, sure := holderOf(filepath.Base(path))
	if holder != "" {
		return fmt.Errorf("pacman is at work on this machine, in the process %s: try again once it is done", holder)
	}
	if !sure {
		return nil
	}
	if now, err := os.Lstat(path); err != nil || !os.SameFile(lock, now) {
		return ignoreMissing(err)
	}
	return os.Remove(path)
}

// holderOf returns a process that has a file with a name open, and whether all the
// processes could be seen.
func holderOf(name string) (process string, sure bool) {
	if space, err := os.Readlink(filepath.Join(processes, "self/ns/pid")); err != nil || space != firstNamespace {
		return "", false
	}
	entries, err := os.ReadDir(processes)
	if err != nil {
		return "", false
	}
	gone := func(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) }
	sure = true
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		directory := filepath.Join(processes, entry.Name(), "fd")
		files, err := os.ReadDir(directory)
		if err != nil && !gone(err) {
			sure = false
		}
		for _, file := range files {
			target, err := os.Readlink(filepath.Join(directory, file.Name()))
			if err != nil && !gone(err) {
				sure = false
			}
			if filepath.Base(strings.TrimSuffix(target, " (deleted)")) == name {
				return entry.Name(), sure
			}
		}
	}
	return "", sure
}
