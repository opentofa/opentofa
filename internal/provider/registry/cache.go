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

// CacheDir returns the directory of the providers of the user, which all the
// configurations share.
func CacheDir() (string, error) {
	dir := os.Getenv(CacheVariable)
	if dir == "" {
		home, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, "tofa")
	}
	return filepath.Abs(filepath.Join(dir, "providers"))
}

// versionDir returns the directory of a version of a provider. It has one
// directory by platform.
func versionDir(cache string, address Address, version string) string {
	return filepath.Join(cache, address.Host, address.Namespace, address.Type, version)
}

// lockDir waits until no other command has locked a directory, then locks it.
// The lock goes with the command, however it ends.
func lockDir(ctx context.Context, dir string) (unlock func(), err error) {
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
