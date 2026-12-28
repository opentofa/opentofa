// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Package is a package of Debian and its derivatives. Its content is the list
// of its files, as found on the machine.
type Package struct{}

var (
	validPackage = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*[a-z0-9+.](:[a-z0-9-]+)?$`)
	validVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+:~-]*$`)
)

// Key returns the attribute that identifies a package.
func (Package) Key() string { return "name" }

// Arguments returns the arguments of a package.
func (Package) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			if !validPackage.MatchString(value) {
				return "This is not the name of a package."
			}
			return ""
		}},
		"version": {Check: func(value string) string {
			if !validVersion.MatchString(value) {
				return "This is not the version of a package."
			}
			return ""
		}},
	}
}

// Object returns the package that the arguments describe. Any version
// satisfies a package without version.
func (Package) Object(arguments map[string]string) *Object {
	return declared(arguments)
}

// Read returns the package with a name, nil when it is not installed.
func (Package) Read(root, name string) (*Object, error) {
	status, err := output(root, "dpkg-query", "--show", "--showformat", "${db:Status-Status} ${Version}\n", name)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this machine has no dpkg: only the packages of Debian and its derivatives are managed")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(status) {
		version, installed := strings.CutPrefix(strings.TrimSpace(line), "installed ")
		if !installed {
			continue
		}
		content, err := manifest(root, name)
		if err != nil {
			return nil, err
		}
		return &Object{Attributes: map[string]string{"name": name, "version": version}, Content: content}, nil
	}
	return nil, nil
}

// manifest lists the files of a package, one per line: the SHA-256 sum, the
// permissions and the path. Another word replaces the sum of what is not a
// file that can be read.
func manifest(root, name string) ([]byte, error) {
	list, err := output(root, "dpkg-query", "--listfiles", name)
	if err != nil {
		return nil, err
	}
	var paths []string
	for line := range strings.Lines(list) {
		// The other lines tell about diversions.
		if path := strings.TrimSuffix(line, "\n"); filepath.IsAbs(path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	// Its bytes are not nil, also for a package without files.
	text := bytes.NewBuffer([]byte{})
	for _, path := range slices.Compact(paths) {
		target := filepath.Join(root, path)
		info, err := os.Lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(text, "missing - %s\n", path)
		case err != nil:
			fmt.Fprintf(text, "unreadable - %s\n", path)
		case info.Mode()&fs.ModeSymlink != 0:
			link, _ := os.Readlink(target)
			sum := sha256.Sum256([]byte(link))
			fmt.Fprintf(text, "link:%s - %s\n", hex.EncodeToString(sum[:]), path)
		case info.Mode().IsRegular():
			sum, err := digestFile(target)
			if err != nil {
				sum = "unreadable"
			}
			fmt.Fprintf(text, "%s %s %s\n", sum, octal(info.Mode()), path)
		}
	}
	return text.Bytes(), nil
}

func digestFile(path string) (sum string, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// WithoutFiles removes the files that are managed on their own from the
// content of a package.
func WithoutFiles(content []byte, managed map[string]bool) []byte {
	kept := []byte{}
	for line := range bytes.Lines(content) {
		fields := strings.SplitN(strings.TrimSuffix(string(line), "\n"), " ", 3)
		if len(fields) < 3 || !managed[fields[2]] {
			kept = append(kept, line...)
		}
	}
	return kept
}

// Write installs a package, or changes its version.
func (Package) Write(root string, object *Object) error {
	if err := updateLists(root); err != nil {
		return err
	}
	name, version := object.Attributes["name"], object.Attributes["version"]
	wanted := name
	arguments := []string{"install"}
	if version != "" {
		wanted += "=" + version
		arguments = append(arguments, "--allow-downgrades")
	}
	return apt(root, name, "Inst", append(arguments, wanted)...)
}

// Removable tells that a package that was already installed is kept: the
// machine may need it.
func (Package) Removable(adopted bool) bool { return !adopted }

// Delete removes a package. Its configuration files stay, as with apt.
func (Package) Delete(root, name string) error {
	return apt(root, name, "Remv", "remove", name)
}

// apt runs apt-get, once a simulation has shown that it does what is asked to
// this very package, and removes no other one.
func apt(root, name, step string, arguments ...string) error {
	options := append([]string{
		"--yes", "--quiet",
		"--option", "DPkg::Lock::Timeout=60",
		"--option", "Dpkg::Options::=--force-confdef",
		"--option", "Dpkg::Options::=--force-confold",
	}, arguments...)
	plan, err := output(root, "apt-get", append([]string{"--simulate"}, options...)...)
	if err != nil {
		return err
	}
	bare, _, _ := strings.Cut(name, ":")
	found := false
	var removed []string
	lines := bufio.NewScanner(strings.NewReader(plan))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 2 {
			continue
		}
		other, _, _ := strings.Cut(fields[1], ":")
		found = found || fields[0] == step && other == bare
		if fields[0] == "Remv" && other != bare {
			removed = append(removed, fields[1])
		}
	}
	if len(removed) > 0 {
		return fmt.Errorf("this would also remove %s: nothing was done", strings.Join(removed, ", "))
	}
	if !found {
		return fmt.Errorf("apt has no package named %s to handle", name)
	}
	_, err = output(root, "apt-get", options...)
	return err
}

var updated = struct {
	sync.Mutex
	roots map[string]bool
}{roots: map[string]bool{}}

// updateLists updates the lists of packages, once for each run.
func updateLists(root string) error {
	updated.Lock()
	defer updated.Unlock()
	if updated.roots[root] {
		return nil
	}
	if _, err := output(root, "apt-get", "--quiet", "--option", "DPkg::Lock::Timeout=60", "update"); err != nil {
		return err
	}
	updated.roots[root] = true
	return nil
}
