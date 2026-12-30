// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// CacheVariable is the environment variable that gives another directory to the
// cache.
const CacheVariable = "TOFA_CACHE_DIR"

// Providers is the name of the directory of the providers in the cache.
const Providers = "providers"

// CacheDir returns a directory of the cache of the user, which all the
// configurations share.
func CacheDir(name string) (string, error) {
	dir := os.Getenv(CacheVariable)
	if dir == "" {
		home, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, "tofa")
	}
	return filepath.Abs(filepath.Join(dir, name))
}

// versionDir returns the directory of a version of a provider. It has one
// directory by platform.
func versionDir(cache string, address Address, version string) string {
	return filepath.Join(cache, address.Host, address.Namespace, address.Repository, address.Type, version)
}

// LockDir waits until no other command has locked a directory, then locks it.
// The lock goes with the command, however it ends.
func LockDir(ctx context.Context, dir string) (unlock func(), err error) {
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = file.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return nil, errors.Join(&os.PathError{Op: "lock", Path: dir, Err: err}, file.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(context.Cause(ctx), file.Close())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Temporary makes a directory in one that is locked, once it has removed those
// that were left there: only a command that was killed leaves one.
func Temporary(parent string) (dir string, remove func(), err error) {
	left, err := filepath.Glob(filepath.Join(parent, ".tmp-*"))
	if err != nil {
		return "", nil, err
	}
	for _, dir := range left {
		if err := os.RemoveAll(dir); err != nil {
			return "", nil, err
		}
	}
	dir, err = os.MkdirTemp(parent, ".tmp-*")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

// Swap gives its name to a directory made in a temporary one, where it puts the
// former directory that had it. A stop between the two leaves none: the next
// command installs it again.
func Swap(temporary, made, name string) error {
	// A provider that runs keeps its files.
	if err := os.Rename(name, filepath.Join(temporary, "former")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(made, name)
}
