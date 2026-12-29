// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// archiveMark is the file that tells what a directory was extracted from.
const archiveMark = ".tofa-archive"

// Archive is a directory that holds what is in an archive of the machine.
type Archive struct{}

// Key returns the attribute that identifies an archive.
func (Archive) Key() string { return "path" }

// Arguments returns the arguments of an archive.
func (Archive) Arguments() map[string]Argument {
	return map[string]Argument{
		"path":   {Required: true, Check: checkPath},
		"sha256": {Required: true, Check: checkSum},
		"strip":  {Check: checkNumber},
		"source": {Required: true, Option: true, Check: func(value string) string {
			if problem := checkPath(value); problem != "" {
				return problem
			}
			if archiveKind(value) == "" {
				return "The name of an archive ends in .tar, .tar.gz, .tgz or .zip."
			}
			return ""
		}},
	}
}

func archiveKind(name string) string {
	for suffix, kind := range map[string]string{".tar": "tar", ".tar.gz": "gzip", ".tgz": "gzip", ".zip": "zip"} {
		if strings.HasSuffix(name, suffix) {
			return kind
		}
	}
	return ""
}

// Object returns the archive that the arguments describe.
func (Archive) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: copySet(arguments, map[string]string{"strip": "0"}, "path", "sha256", "strip"),
		Options:    copySet(arguments, map[string]string{}, "source"),
	}
}

// Read returns the archive that a directory comes from, nil when there is no
// directory.
func (Archive) Read(root, path string) (*Object, error) {
	target := filepath.Join(root, path)
	text, err := os.ReadFile(filepath.Join(target, archiveMark))
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(target); err == nil {
			return nil, fmt.Errorf("%s exists and does not come from an archive", target)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	attributes := map[string]string{}
	if err := json.Unmarshal(text, &attributes); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(target, archiveMark), err)
	}
	return &Object{Attributes: map[string]string{"path": path, "sha256": attributes["sha256"], "strip": attributes["strip"]}}, nil
}

// Write extracts the archive next to the directory, then replaces it.
func (Archive) Write(root string, object *Object) (err error) {
	target, source := filepath.Join(root, object.Attributes["path"]), object.Options["source"]
	strip, err := strconv.Atoi(object.Attributes["strip"])
	if err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(root, source))
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if sum, err := sumOf(file); err != nil {
		return err
	} else if sum != object.Attributes["sha256"] {
		return fmt.Errorf("the SHA-256 of %s is %s, not the declared one: nothing was extracted", source, sum)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	work, err := os.MkdirTemp(filepath.Dir(target), ".tofa-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	fresh, old := filepath.Join(work, "new"), filepath.Join(work, "old")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(fresh, 0o755); err != nil {
		return err
	}
	if err := extract(file, archiveKind(source), fresh, strip); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	mark, err := json.Marshal(map[string]string{"sha256": object.Attributes["sha256"], "strip": object.Attributes["strip"]})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(fresh, archiveMark), mark, 0o644); err != nil {
		return err
	}
	if err := os.Rename(target, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(fresh, target); err != nil {
		if back := os.Rename(old, target); back != nil && !errors.Is(back, fs.ErrNotExist) {
			return errors.Join(err, back)
		}
		return err
	}
	return nil
}

// extract writes what an archive holds in a directory, and nothing outside of
// it.
func extract(file *os.File, kind, directory string, strip int) error {
	inside, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = inside.Close() }()
	count := 0
	add := func(name string, mode fs.FileMode, link string, hard bool, content io.Reader) error {
		name, ok := stripped(name, strip)
		if !ok {
			return nil
		}
		if name == archiveMark {
			return fmt.Errorf("an archive cannot hold %s", archiveMark)
		}
		count++
		if mode.IsDir() {
			return inside.MkdirAll(name, 0o755)
		}
		if err := inside.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		switch {
		case hard:
			linked, ok := stripped(link, strip)
			if !ok {
				return fmt.Errorf("%s is a link to %s, which is not extracted", name, link)
			}
			return inside.Link(linked, name)
		case mode&fs.ModeSymlink != 0:
			return inside.Symlink(link, name)
		case !mode.IsRegular():
			return fmt.Errorf("%s is neither a file, a directory nor a link", name)
		}
		out, err := inside.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, content)
		// Without the special bits, and without the right to write for others.
		return errors.Join(err, out.Chmod(mode.Perm()&^0o022), out.Close())
	}
	if kind == "zip" {
		err = readZip(file, add)
	} else {
		err = readTar(file, kind == "gzip", add)
	}
	if err == nil && count == 0 {
		return errors.New("there is nothing to extract")
	}
	return err
}

// stripped returns a name without its first directories, and false when
// nothing is left of it.
func stripped(name string, strip int) (string, bool) {
	parts := strings.Split(path.Clean(name), "/")
	if len(parts) <= strip {
		return "", false
	}
	name = path.Join(parts[strip:]...)
	return name, name != "."
}

type addFile func(name string, mode fs.FileMode, link string, hard bool, content io.Reader) error

func readTar(reader io.Reader, compressed bool, add addFile) error {
	if compressed {
		unzipped, err := gzip.NewReader(reader)
		if err != nil {
			return err
		}
		reader = unzipped
	}
	for archive := tar.NewReader(reader); ; {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := add(header.Name, header.FileInfo().Mode(), header.Linkname, header.Typeflag == tar.TypeLink, archive); err != nil {
			return err
		}
	}
}

func readZip(file *os.File, add addFile) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return err
	}
	for _, entry := range archive.File {
		if err := addZipped(entry, add); err != nil {
			return err
		}
	}
	return nil
}

func addZipped(entry *zip.File, add addFile) error {
	content, err := entry.Open()
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	link := ""
	if entry.Mode()&fs.ModeSymlink != 0 {
		target, err := io.ReadAll(content)
		if err != nil {
			return err
		}
		link = string(target)
	}
	return add(entry.Name, entry.Mode(), link, false, content)
}

// Removable is always true: only what comes from an archive is read.
func (Archive) Removable(bool) bool { return true }

// Delete removes the directory and all that it holds.
func (a Archive) Delete(root, path string) error {
	if existing, err := a.Read(root, path); err != nil || existing == nil {
		return err
	}
	return os.RemoveAll(filepath.Join(root, path))
}
