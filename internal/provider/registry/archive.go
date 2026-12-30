// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/sumdb/dirhash"
)

// What an archive may hold at most: the largest providers have some files and
// less than one gigabyte.
const (
	maxFiles    = 1000
	maxUnpacked = 4 << 30
)

// Unpack puts the files of an archive in a new directory. The archive must have
// one program whose name starts with one of the given ones, at its root.
func Unpack(archive, dir string, programs ...string) error {
	return unpack(archive, dir, programs, maxFiles, maxUnpacked)
}

func unpack(archive, dir string, programs []string, files int, left int64) (err error) {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, reader.Close()) }()
	if len(reader.File) > files {
		return fmt.Errorf("the archive has more than %d files", files)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	// Nothing is written outside of the root, whatever the names are.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	for _, file := range reader.File {
		if !filepath.IsLocal(file.Name) || strings.ContainsAny(file.Name, "\\\n") || path.Clean(file.Name) != strings.TrimSuffix(file.Name, "/") {
			return fmt.Errorf("the archive has a file with the name %q", file.Name)
		}
		if file.Mode().IsDir() {
			if err := root.MkdirAll(path.Clean(file.Name), 0o755); err != nil {
				return err
			}
			continue
		}
		if !file.Mode().IsRegular() {
			return fmt.Errorf("the archive has %s, which is not a file", file.Name)
		}
		if err := root.MkdirAll(path.Dir(file.Name), 0o755); err != nil {
			return err
		}
		written, err := unpackFile(root, file, isProgram(file.Name, programs), left)
		if err != nil {
			return err
		}
		left -= written
	}
	_, err = findProgram(dir, programs)
	return err
}

func unpackFile(root *os.Root, file *zip.File, executable bool, left int64) (written int64, err error) {
	from, err := file.Open()
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, from.Close()) }()
	mode := os.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	to, err := root.OpenFile(file.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	// The size that the archive tells may be wrong.
	written, err = io.Copy(to, io.LimitReader(from, left+1))
	if err == nil && written > left {
		err = errors.New("the files of the archive are too large")
	}
	return written, errors.Join(err, to.Close())
}

// isProgram tells whether a name is the one of a provider, such as
// terraform-provider-random or terraform-provider-random_v3.7.2_x5.
func isProgram(name string, programs []string) bool {
	return slices.ContainsFunc(programs, func(program string) bool {
		return name == program || strings.HasPrefix(name, program+"_") && !strings.Contains(name, "/")
	})
}

// findProgram returns the path of the program of an unpacked archive.
func findProgram(dir string, programs []string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var found []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && isProgram(entry.Name(), programs) {
			found = append(found, filepath.Join(dir, entry.Name()))
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("the archive has %d programs with the name %s, not one", len(found), strings.Join(programs, " or "))
	}
	return found[0], nil
}

// HashPackage returns the hash of the files of an unpacked archive, as OpenTofu
// makes it.
func HashPackage(dir string) (string, error) {
	return dirhash.HashDir(dir, "", dirhash.Hash1)
}
