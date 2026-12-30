// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var validSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

func checkSum(value string) string {
	if !validSum.MatchString(value) {
		return "The SHA-256 of a file has 64 digits, from 0 to 9 and from a to f."
	}
	return ""
}

// Download is a file that the machine gets from a server. Its sum tells what
// it holds.
type Download struct{}

// Key returns the attribute that identifies a download.
func (Download) Key() string { return "path" }

// Arguments returns the arguments of a download.
func (Download) Arguments() map[string]Argument {
	arguments := ownership()
	arguments["path"] = Argument{Required: true, Check: checkPath}
	arguments["mode"] = Argument{Check: checkMode}
	arguments["sha256"] = Argument{Required: true, Check: checkSum}
	arguments["url"] = Argument{Required: true, Option: true, Check: func(value string) string {
		if strings.HasPrefix(value, ociScheme) {
			return checkRepository(value)
		}
		if !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") || strings.ContainsAny(value, " \n\r\t") {
			return "The address of a download starts with https://, http:// or oci://."
		}
		return ""
	}}
	return arguments
}

// Object returns the download that the arguments describe.
func (Download) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: copySet(arguments, map[string]string{"mode": defaultMode}, "path", "mode", "sha256", "owner", "group"),
		Options:    copySet(arguments, map[string]string{}, "url"),
	}
}

// Read returns the file at a path, nil when there is none.
func (Download) Read(root, path string) (*Object, error) {
	file, err := openFile(root, path)
	if err != nil || file == nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	sum, err := sumOf(file)
	if err != nil {
		return nil, err
	}
	attributes, err := withOwner(root, info, map[string]string{"path": path, "mode": octal(info.Mode()), "sha256": sum})
	return &Object{Attributes: attributes}, err
}

// Write gets the file again only when the one in place is another one.
func (d Download) Write(root string, object *Object) error {
	path, want := object.Attributes["path"], object.Attributes["sha256"]
	existing, err := d.Read(root, path)
	if err != nil {
		return err
	}
	return replaceFile(root, object, func(file *os.File) error {
		if existing != nil && existing.Attributes["sha256"] == want {
			old, err := openFile(root, path)
			if err != nil {
				return err
			}
			if old == nil {
				return fmt.Errorf("%s was removed meanwhile: nothing was done", path)
			}
			defer func() { _ = old.Close() }()
			if _, err := io.Copy(file, old); err != nil {
				return err
			}
		} else if err := fetch(object.Options["url"], want, file); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		got, err := sumOf(file)
		if err == nil && got != want {
			err = fmt.Errorf("the SHA-256 of %s is %s, not the declared one: %s did not change", object.Options["url"], got, path)
		}
		return err
	})
}

// intoFile is the name that the file of outputInto has for its command. The owner of
// the directory of a file can put a link in place of it, at any time, and the command
// would write where it leads: this name is the one of what was opened.
const intoFile = "/dev/fd/3"

// outputInto runs a command that writes in an open file.
func outputInto(file *os.File, input io.Reader, name string, arguments ...string) (string, error) {
	command := exec.Command(name, arguments...)
	command.Stdin, command.ExtraFiles = input, []*os.File{file}
	return outputOfCommand(command)
}

// fetch writes what an address holds in a file, with a program of the machine:
// the agent stays small, and uses the proxy and the authorities of the
// machine. The sum names the file in an OCI registry.
func fetch(url, sum string, file *os.File) error {
	if strings.HasPrefix(url, ociScheme) {
		return fetchBlob(url, sum, file)
	}
	_, err := outputInto(file, nil, "curl", "--fail", "--silent", "--show-error", "--location", "--globoff",
		"--connect-timeout", "20", "--retry", "3", "--output", intoFile, "--", url)
	if errors.Is(err, exec.ErrNotFound) {
		_, err = outputInto(file, nil, "wget", "--no-verbose", "--timeout=20", "--tries=3", "--output-document="+intoFile, "--", url)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("this machine has neither curl nor wget")
	}
	return err
}

func sumOf(reader io.Reader) (string, error) {
	hash := sha256.New()
	_, err := io.Copy(hash, reader)
	return hex.EncodeToString(hash.Sum(nil)), err
}

// Removable tells that a file that was already there is kept.
func (Download) Removable(adopted bool) bool { return !adopted }

// Delete removes the file.
func (Download) Delete(root, path string) error { return File{}.Delete(root, path) }
