// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// files is where the files of a state are, by name: the state, and its contents,
// whose names start with those of their directory. They are encrypted before, unless
// the state is in clear.
type files interface {
	// path tells where a file is, for the messages.
	path(name string) string
	// read returns a file. The error is fs.ErrNotExist when there is none.
	read(name string) ([]byte, error)
	exists(name string) (bool, error)
	// write replaces a file at once, so that an interruption leaves the old
	// content or the new one.
	write(name string, content []byte) error
	// add writes a file that the state does not name: when the last state could not be
	// sent, it waits with it.
	add(name string, content []byte) error
	// remove deletes a file, which may be absent.
	remove(name string) error
	// list returns the names of the files of a directory, which may be absent.
	list(directory string) ([]string, error)
	// names is list for whoever only reads the files, and does not hold the lock.
	names(directory string) ([]string, error)
	// lock keeps others from changing the files until unlock is called.
	lock() (unlock func() error, err error)
	// gone returns an error when there is no state because it went elsewhere.
	gone() error
	// ready tells whether the files can still be written.
	ready() error
}

// localFiles are the files of a directory of this computer.
type localFiles string

func (d localFiles) path(name string) string { return filepath.Join(string(d), name) }

func (d localFiles) read(name string) ([]byte, error) { return os.ReadFile(d.path(name)) }

func (d localFiles) exists(name string) (bool, error) {
	_, err := os.Stat(d.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (d localFiles) write(name string, content []byte) error {
	path := d.path(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFile(path, content)
}

func (d localFiles) add(name string, content []byte) error { return d.write(name, content) }

func (d localFiles) remove(name string) error {
	if err := os.Remove(d.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (d localFiles) list(directory string) ([]string, error) {
	entries, err := os.ReadDir(d.path(directory))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		names = append(names, directory+"/"+entry.Name())
	}
	return names, nil
}

func (d localFiles) names(directory string) ([]string, error) { return d.list(directory) }

func (localFiles) gone() error { return nil }

func (localFiles) ready() error { return nil }

// lock holds until the returned function is called or the process ends.
func (d localFiles) lock() (unlock func() error, err error) {
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(d.path(lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return file.Close, nil
}
