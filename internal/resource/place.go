// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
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
func place(root, path string) (*os.Root, string, error) {
	path = filepath.Join("/", path)
	if path == "/" {
		return openPlace(root, ".")
	}
restart:
	for range maxLinks {
		current := "/"
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for at, part := range parts[:len(parts)-1] {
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
			current = next
		}
		return openPlace(filepath.Join(root, current), parts[len(parts)-1])
	}
	return nil, "", fmt.Errorf("%s: too many links lead to it", path)
}

func openPlace(directory, name string) (*os.Root, string, error) {
	opened, err := os.OpenRoot(directory)
	return opened, name, err
}

// onlyOurs tells that only root, or the account that runs this, changes what a
// directory holds.
func onlyOurs(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == 0 || int(stat.Uid) == os.Geteuid()) && info.Mode().Perm()&0o022 == 0
}
