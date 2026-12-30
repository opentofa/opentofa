// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Where the mounts are. The tests use other files.
var (
	fstab     = "/etc/fstab"
	mountInfo = "/proc/self/mountinfo"
)

// Mount is a file system: mounted now, and when the machine starts.
type Mount struct{}

// Key returns the attribute that identifies a mount.
func (Mount) Key() string { return "path" }

// Arguments returns the arguments of a mount.
func (Mount) Arguments() map[string]Argument {
	word := func(value string) string {
		if value == "" || strings.ContainsAny(value, " \t\r\n\\#") {
			return "The value is one word."
		}
		return ""
	}
	return map[string]Argument{
		"path": {Required: true, Check: func(value string) string {
			if problem := checkPath(value); problem != "" {
				return problem
			}
			return word(value)
		}},
		"source":  {Required: true, Text: true, Check: word},
		"type":    {Required: true, Check: word},
		"options": {Text: true, Check: word},
	}
}

// Object returns the mount that the arguments describe.
func (Mount) Object(arguments map[string]string) *Object {
	return &Object{Attributes: copySet(arguments, map[string]string{"options": "defaults", "mounted": "true"}, "path", "source", "type", "options")}
}

// Read returns the mount at a path, nil when there is none.
func (Mount) Read(root, path string) (*Object, error) {
	if err := running(root); err != nil {
		return nil, err
	}
	text, err := os.ReadFile(fstab)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	mounted, err := isMounted(path)
	if err != nil {
		return nil, err
	}
	attributes := map[string]string{"path": path, "source": "", "type": "", "options": "", "mounted": strconv.FormatBool(mounted)}
	found := false
	for line := range strings.Lines(string(text)) {
		if fields := mountFields(line); fields != nil && fields[1] == path {
			found = true
			attributes["source"], attributes["type"], attributes["options"] = fields[0], fields[2], fields[3]
		}
	}
	if !found && !mounted {
		return nil, nil
	}
	return &Object{Attributes: attributes}, nil
}

// mountFields returns the fields of a line of fstab, nil when it is not a
// mount.
func mountFields(line string) []string {
	fields := strings.Fields(line)
	if len(fields) < 3 || strings.HasPrefix(fields[0], "#") {
		return nil
	}
	if len(fields) == 3 {
		fields = append(fields, "defaults")
	}
	return fields
}

func isMounted(path string) (bool, error) {
	text, err := os.ReadFile(mountInfo)
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(text)) {
		if fields := strings.Fields(line); len(fields) > 4 && fields[4] == path {
			return true, nil
		}
	}
	return false, nil
}

// Write mounts the file system, and does it again when something changed. When
// that fails, fstab is as before: a wrong line can stop the next start.
func (m Mount) Write(root string, object *Object) error {
	a := object.Attributes
	existing, err := m.Read(root, a["path"])
	if err != nil {
		return err
	}
	point, err := mountPoint(root, a["path"])
	if err != nil {
		return err
	}
	before, err := os.ReadFile(fstab)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	line := strings.Join([]string{a["source"], a["path"], a["type"], a["options"], "0", "0"}, " ") + "\n"
	if err := writeFstab(root, withoutMount(string(before), a["path"])+line); err != nil {
		return err
	}
	if existing != nil && existing.Attributes["mounted"] == "true" {
		if _, err := output(root, "umount", "--", a["path"]); err != nil {
			return errors.Join(err, writeFstab(root, string(before)))
		}
	}
	_, err = output(root, "mount", "--", a["path"])
	if err == nil && point != "" {
		// A link may have come since: whatever it led to is freed.
		if mounted, unknown := isMounted(point); unknown != nil || !mounted {
			_, undone := output(root, "umount", "--", a["path"])
			err = errors.Join(errors.New("it was mounted somewhere else, where a link led"), unknown, undone)
		}
	}
	if err != nil {
		err = errors.Join(err, writeFstab(root, string(before)))
		if existing != nil && existing.Attributes["mounted"] == "true" && existing.Attributes["source"] != "" {
			_, back := output(root, "mount", "--", a["path"])
			err = errors.Join(err, back)
		}
		return fmt.Errorf("%s is not mounted, and %s is as before: %w", a["path"], fstab, err)
	}
	return nil
}

// mountPoint refuses a path with a link that someone else than root can change: a file
// system must not be mounted where its owner chooses. It returns where the file system
// will be, empty when only root can change it.
func mountPoint(root, path string) (string, error) {
	directory, name, err := place(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil // The command tells it.
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = directory.Close() }()
	if info, err := directory.Stat("."); err != nil || onlyOurs(info) {
		return "", err
	}
	for part := name; part != "."; part = filepath.Dir(part) {
		info, err := directory.Lstat(part)
		if err != nil {
			return "", ignoreMissing(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s goes through a link that someone else than root can change: nothing was mounted", path)
		}
	}
	return filepath.Join(directory.Name(), name), nil
}

// withoutMount returns the lines of fstab without those of a path.
func withoutMount(text, path string) string {
	var kept strings.Builder
	for line := range strings.Lines(text) {
		if fields := mountFields(line); fields == nil || fields[1] != path {
			kept.WriteString(strings.TrimSuffix(line, "\n") + "\n")
		}
	}
	return kept.String()
}

// writeFstab changes fstab, and what systemd made of it.
func writeFstab(root, text string) error {
	if err := writeSystemFile(root, fstab, text); err != nil {
		return err
	}
	_, err := output(root, "systemctl", "daemon-reload")
	return err
}

// Removable tells that a mount that was already there is kept.
func (Mount) Removable(adopted bool) bool { return !adopted }

// Delete unmounts the file system. What it holds stays.
func (Mount) Delete(root, path string) error {
	mounted, err := isMounted(path)
	if err != nil {
		return err
	}
	if mounted {
		if _, err := output(root, "umount", "--", path); err != nil {
			return err
		}
	}
	text, err := os.ReadFile(fstab)
	if err != nil {
		return ignoreMissing(err)
	}
	return writeFstab(root, withoutMount(string(text), path))
}
