// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// maxLinks is how many links lead to a directory, at most.
const maxLinks = 40

// place opens the directory that what is done at a path of a root stays in, and
// returns the name of the path there.
//
// The owner of a directory can put a link in place of what it holds, at any time.
// When this runs as root, such a link would have root write where its owner
// cannot. So the first directory of the path that someone else can change is the
// one that is opened: whatever is below is reached from it, and a link that leads
// out of it is refused. Above it, only root chooses the links, and they are
// followed inside the root. Without such a directory, the parent of the path is
// opened.
func place(root, path string) (*os.Root, string, error) { return locate(root, path, false) }

// placeOf does the same for what a path leads to: when only root can change the
// directory of the path, and the path is a link, its target is taken instead.
func placeOf(root, path string) (*os.Root, string, error) { return locate(root, path, true) }

func locate(root, path string, follow bool) (*os.Root, string, error) {
	path = filepath.Join("/", path)
	if path == "/" {
		return openPlace(root, ".")
	}
restart:
	for range maxLinks {
		current := "/"
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		last := len(parts) - 1
		for at, part := range parts {
			if at == last && !follow {
				break
			}
			info, err := os.Stat(filepath.Join(root, current))
			if err != nil {
				return nil, "", err
			}
			if !onlyOurs(info) {
				return openPlace(filepath.Join(root, current), filepath.Join(parts[at:]...))
			}
			next := filepath.Join(current, part)
			if info, err = os.Lstat(filepath.Join(root, next)); err != nil {
				return nil, "", err
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				target, err := os.Readlink(filepath.Join(root, next))
				if err != nil {
					return nil, "", err
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(current, target)
				}
				path = filepath.Join(append([]string{"/", target}, parts[at+1:]...)...)
				continue restart
			}
			if at < last {
				current = next
			}
		}
		return openPlace(filepath.Join(root, current), parts[last])
	}
	return nil, "", fmt.Errorf("%s: too many links lead to it", path)
}

func openPlace(directory, name string) (*os.Root, string, error) {
	opened, err := os.OpenRoot(directory)
	return opened, name, err
}

// lstat describes what is at a path.
func lstat(root, path string) (fs.FileInfo, error) {
	directory, name, err := place(root, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	return directory.Lstat(name)
}

// openRegular opens the regular file that has a name in a directory, nil when there
// is none. The target is how errors name it.
func openRegular(directory *os.Root, name, target string) (*os.File, error) {
	info, err := directory.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s exists and is not a regular file", target)
	}
	// It may have become something else since: it is what was opened that counts.
	file, err := stillRegular(directory.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return nil, err
	}
	if err := hasName(directory, name, file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// openDirectory opens the directory that has a name in another one.
func openDirectory(directory *os.Root, name string) (*os.File, error) {
	opened, err := directory.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	if err := hasName(directory, name, opened); err != nil {
		return nil, errors.Join(err, opened.Close())
	}
	return opened, nil
}

// hasName tells whether an opened file is the one that has a name, and not one where a
// link leads. A root follows the links that stay in it, even with O_NOFOLLOW.
func hasName(directory *os.Root, name string, opened *os.File) error {
	info, err := opened.Stat()
	if err != nil {
		return err
	}
	if named, err := directory.Lstat(name); err != nil || !os.SameFile(info, named) {
		return errors.Join(fmt.Errorf("%s is a link, or was replaced while it was opened", opened.Name()), err)
	}
	return nil
}

// stillRegular closes an opened file that is not a regular one.
func stillRegular(file *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", file.Name())
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// onlyOurs tells that only root, or the account that runs this, changes what a
// directory holds.
func onlyOurs(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == 0 || int(stat.Uid) == os.Geteuid()) && info.Mode().Perm()&0o022 == 0
}
