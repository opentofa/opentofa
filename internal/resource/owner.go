// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

var validAccount = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)

// ownership holds the arguments of what belongs to a user and a group.
func ownership() map[string]Argument {
	check := func(value string) string {
		if !validAccount.MatchString(value) {
			return "This is not the name of an account."
		}
		return ""
	}
	return map[string]Argument{"owner": {Check: check}, "group": {Check: check}}
}

// withOwner adds the owner and the group of a file to attributes.
func withOwner(root string, info fs.FileInfo, attributes map[string]string) (map[string]string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return attributes, nil
	}
	var err error
	if attributes["owner"], err = accountName(root, "passwd", stat.Uid); err != nil {
		return nil, err
	}
	attributes["group"], err = accountName(root, "group", stat.Gid)
	return attributes, err
}

// accountName returns the name of a user or of a group, or its number when it
// has none.
func accountName(root, database string, id uint32) (string, error) {
	number := strconv.FormatUint(uint64(id), 10)
	fields, err := account(root, database, func(fields []string) bool { return fields[2] == number }, number)
	if err != nil || fields == nil {
		return number, err
	}
	return fields[0], nil
}

// accountID returns the number of a user or of a group.
func accountID(root, database, name string) (int, error) {
	// What belongs to an account without a name is read as a number.
	if id, err := strconv.Atoi(name); err == nil {
		return id, nil
	}
	fields, err := account(root, database, func(fields []string) bool { return fields[0] == name }, name)
	if err != nil {
		return 0, err
	}
	if fields == nil {
		return 0, fmt.Errorf("there is no %s in %s", name, database)
	}
	return strconv.Atoi(fields[2])
}

// account finds a line in the files of the accounts, or else asks getent,
// which also knows those of a directory server.
func account(root, database string, matches func([]string) bool, key string) ([]string, error) {
	text, err := os.ReadFile(filepath.Join(root, "etc", database))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for line := range strings.Lines(string(text)) {
		if fields := strings.Split(strings.TrimSpace(line), ":"); len(fields) > 2 && matches(fields) {
			return fields, nil
		}
	}
	if root != "/" {
		return nil, nil
	}
	return getent(root, database, key)
}

// getent returns the fields of an entry of the accounts, nil when there is
// none.
func getent(root, database, key string) ([]string, error) {
	text, err := output(root, "getent", database, key)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSpace(text), ":"), nil
}

// chown gives a file its declared owner and group. What is not declared stays.
func chown(root string, attributes map[string]string, change func(uid, gid int) error) error {
	uid, gid := -1, -1
	var err error
	if name := attributes["owner"]; name != "" {
		if uid, err = accountID(root, "passwd", name); err != nil {
			return err
		}
	}
	if name := attributes["group"]; name != "" {
		if gid, err = accountID(root, "group", name); err != nil {
			return err
		}
	}
	if uid < 0 && gid < 0 {
		return nil
	}
	return change(uid, gid)
}

// copySet copies the arguments that are set.
func copySet(from map[string]string, to map[string]string, names ...string) map[string]string {
	for _, name := range names {
		if value, ok := from[name]; ok {
			to[name] = value
		}
	}
	return to
}
