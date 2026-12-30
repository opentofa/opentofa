// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/rand"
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
	"syscall"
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
	directory, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	opened, from, err := openArchive(directory, name, filepath.Join(root, path))
	if err != nil || opened == nil {
		return nil, err
	}
	return &Object{Attributes: map[string]string{"path": path, "sha256": from["sha256"], "strip": from["strip"]}}, opened.Close()
}

// openArchive opens the directory that has a name in another one, and tells what it
// was extracted from. There is nothing without such a directory, and one that does
// not come from an archive is an error. The target is how errors name it.
func openArchive(directory *os.Root, name, target string) (opened *os.Root, from map[string]string, err error) {
	info, err := directory.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, foreign(target)
	}
	if opened, err = directory.OpenRoot(name); err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, opened.Close())
			opened = nil
		}
	}()
	// It may have become a link since.
	if now, err := opened.Stat("."); err != nil || !os.SameFile(info, now) {
		return opened, nil, errors.Join(errReplaced, err)
	}
	mark, err := openRegular(opened, archiveMark, filepath.Join(target, archiveMark))
	if err != nil {
		return opened, nil, err
	}
	if mark == nil {
		return opened, nil, foreign(target)
	}
	defer func() { _ = mark.Close() }()
	if err := json.NewDecoder(mark).Decode(&from); err != nil {
		return opened, nil, fmt.Errorf("%s: %w", filepath.Join(target, archiveMark), err)
	}
	return opened, from, nil
}

func foreign(target string) error {
	return fmt.Errorf("%s exists and does not come from an archive", target)
}

// Write extracts the archive next to the directory, then replaces it.
func (Archive) Write(root string, object *Object) (err error) {
	source, target := object.Options["source"], filepath.Join(root, object.Attributes["path"])
	strip, err := strconv.Atoi(object.Attributes["strip"])
	if err != nil {
		return err
	}
	directory, name, err := place(root, object.Attributes["path"])
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	aside := filepath.Join(filepath.Dir(name), ".tofa-"+rand.Text())
	work, err := makeEmpty(directory, aside)
	if err != nil {
		return err
	}
	// What is removed is in the directory that was opened, whatever has its name now.
	defer func() { err = errors.Join(err, removeAll(work), work.Close(), directory.Remove(aside)) }()
	file, err := checkedCopy(root, source, object.Attributes["sha256"], work)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	fresh, err := makeEmpty(work, "new")
	if err != nil {
		return err
	}
	defer func() { _ = fresh.Close() }()
	if err := extract(file, archiveKind(source), fresh, strip); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	mark, err := json.Marshal(map[string]string{"sha256": object.Attributes["sha256"], "strip": object.Attributes["strip"]})
	if err != nil {
		return err
	}
	// A link of the archive must not lead it elsewhere.
	if err := writeNew(fresh, archiveMark, mark); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if err := openTo(fresh, 0o755); err != nil {
		return err
	}
	if err := directory.Rename(name, filepath.Join(aside, "old")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	back := func(err error) error {
		if failed := directory.Rename(filepath.Join(aside, "old"), name); failed != nil && !errors.Is(failed, fs.ErrNotExist) {
			return errors.Join(err, failed)
		}
		return err
	}
	// It is about to be removed: it must be what was read.
	old, _, err := openArchive(work, "old", target)
	if err != nil {
		return back(err)
	}
	if old != nil {
		_ = old.Close()
	}
	if err := directory.Rename(filepath.Join(aside, "new"), name); err != nil {
		return back(err)
	}
	return nil
}

// makeEmpty makes a directory that only this account enters, and opens it. The owner
// of the one that holds it may put another one in its place: that one is refused,
// unless there is nothing in it.
func makeEmpty(directory *os.Root, name string) (*os.Root, error) {
	if err := directory.Mkdir(name, 0o700); err != nil {
		return nil, err
	}
	made, err := directory.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if err := emptyAndOurs(made); err != nil {
		return nil, errors.Join(err, made.Close())
	}
	return made, nil
}

func emptyAndOurs(directory *os.Root) error {
	info, err := directory.Stat(".")
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err == nil && (!onlyOurs(info) || len(entries) > 0) {
		err = errReplaced
	}
	return err
}

var errReplaced = errors.New("someone else replaced a directory while it was made: nothing was done")

// openTo gives a directory its permissions.
func openTo(directory *os.Root, mode fs.FileMode) error {
	opened, err := directory.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(opened.Chmod(mode), opened.Close())
}

func writeNew(directory *os.Root, name string, content []byte) error {
	file, err := directory.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}

// removeAll removes what a directory holds, and not the directory. The mark of an
// archive goes last: without it, nothing would remove the rest later.
func removeAll(directory *os.Root) error {
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != archiveMark {
			err = errors.Join(err, directory.RemoveAll(entry.Name()))
		}
	}
	if err != nil {
		return err
	}
	return directory.RemoveAll(archiveMark)
}

// checkedCopy copies an archive that has a sum in a directory: whoever can change the
// source could do it between its check and its extraction.
func checkedCopy(root, source, sum string, work *os.Root) (*os.File, error) {
	directory, name, err := placeOf(root, source)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	file, err := stillRegular(directory.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	defer func() { _ = file.Close() }()
	copied, err := work.OpenFile("source", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	got, err := sumOf(io.TeeReader(file, copied))
	if err == nil && got != sum {
		err = fmt.Errorf("the SHA-256 of %s is %s, not the declared one: nothing was extracted", source, got)
	}
	if err == nil {
		_, err = copied.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, errors.Join(err, copied.Close())
	}
	return copied, nil
}

// extract writes what an archive holds in a directory, and nothing outside of
// it.
func extract(file *os.File, kind string, inside *os.Root, strip int) (err error) {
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
func (Archive) Delete(root, path string) error {
	directory, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	opened, _, err := openArchive(directory, name, filepath.Join(root, path))
	if err != nil || opened == nil {
		return err
	}
	if err := errors.Join(removeAll(opened), opened.Close()); err != nil {
		return err
	}
	return directory.Remove(name)
}
