// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

var validPublicKey = regexp.MustCompile(`^(ssh-[a-z0-9-]+|ecdsa-sha2-[a-z0-9-]+|sk-[a-z0-9-]+@openssh\.com) [A-Za-z0-9+/]+={0,3}( .*)?$`)

const authorizedKeys = ".ssh/authorized_keys"

// AuthorizedKey is a public key that opens the session of a user over SSH.
// The other keys of the user are left as they are.
type AuthorizedKey struct{}

// Key returns the attribute that identifies it: the user and the key, without
// its comment.
func (AuthorizedKey) Key() string { return "id" }

// Arguments returns the arguments of a key.
func (AuthorizedKey) Arguments() map[string]Argument {
	return map[string]Argument{
		"user": {Required: true, Attributes: []string{"id"}, Check: checkName},
		"key": {Required: true, Attributes: []string{"id", "comment"}, Check: func(value string) string {
			value = strings.TrimSpace(value)
			if strings.ContainsAny(value, "\r\n") || !validPublicKey.MatchString(value) {
				return `This is not a public key, such as "ssh-ed25519 AAAA... name".`
			}
			return ""
		}},
		"options": {Text: true, Check: checkLine},
	}
}

// Object returns the key that the arguments describe.
func (AuthorizedKey) Object(arguments map[string]string) *Object {
	parts := strings.SplitN(strings.TrimSpace(arguments["key"]), " ", 3)
	comment := ""
	if len(parts) == 3 {
		comment = strings.TrimSpace(parts[2])
	}
	return &Object{Attributes: map[string]string{
		"id": strings.Join([]string{arguments["user"], parts[0], parts[1]}, " "), "comment": comment, "options": arguments["options"],
	}}
}

// cutKey returns what is around a key in a line, and false when it holds
// another one.
func cutKey(line, key string) (options, comment string, found bool) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "#") {
		return "", "", false
	}
	before, after, found := strings.Cut(" "+line+" ", " "+key+" ")
	return strings.TrimSpace(before), strings.TrimSpace(after), found
}

// Read returns a key, nil when the user does not have it.
func (AuthorizedKey) Read(root, id string) (*Object, error) {
	user, key, _ := strings.Cut(id, " ")
	home, fields, err := openHome(root, user)
	if errors.Is(err, errNoAccount) || errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	text, err := readKeys(home, fields)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	for line := range strings.Lines(text) {
		if options, comment, found := cutKey(line, key); found {
			return &Object{Attributes: map[string]string{"id": id, "options": options, "comment": comment}}, nil
		}
	}
	return nil, nil
}

var errNoAccount = errors.New("there is no such user")

// openHome opens the directory of a user. The user can put links there: what
// is written as root must stay inside.
func openHome(root, user string) (*os.Root, []string, error) {
	fields, err := account(root, "passwd", func(fields []string) bool { return fields[0] == user }, user)
	if err != nil {
		return nil, nil, err
	}
	if len(fields) < 6 {
		return nil, nil, fmt.Errorf("%s: %w", user, errNoAccount)
	}
	directory, name, err := placeOf(root, fields[5])
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = directory.Close() }()
	home, err := directory.OpenRoot(name)
	return home, fields, err
}

// readKeys returns what the file of the keys of a user holds. The user can make it a
// link, or a link of the kernel, to a file of someone else in the same home: its
// content would then become the one of a file of the user.
func readKeys(home *os.Root, fields []string) (string, error) {
	file, err := stillRegular(home.OpenFile(authorizedKeys, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && strconv.Itoa(int(stat.Uid)) != fields[2] {
		readable := info.Mode()&0o004 != 0 || info.Mode()&0o040 != 0 && strconv.Itoa(int(stat.Gid)) == fields[3]
		for name, kind := range map[string]fs.FileMode{path.Dir(authorizedKeys): fs.ModeDir, authorizedKeys: 0} {
			if found, err := home.Lstat(name); err != nil || found.Mode().Type() != kind || kind == 0 && !os.SameFile(found, info) {
				readable = false
			}
		}
		if !readable {
			return "", fmt.Errorf("%s, in the home of %s, leads to a file of another account: nothing was done", authorizedKeys, fields[0])
		}
	}
	text, err := io.ReadAll(file)
	return string(text), err
}

// Write adds the key, or changes its options and its comment.
func (k AuthorizedKey) Write(root string, object *Object) error {
	user, key, _ := strings.Cut(object.Attributes["id"], " ")
	line := strings.TrimSpace(object.Attributes["options"] + " " + key + " " + object.Attributes["comment"])
	return changeKeys(root, user, key, line+"\n")
}

// changeKeys replaces the line of a key by another one, or by nothing.
func changeKeys(root, user, key, with string) (err error) {
	home, fields, err := openHome(root, user)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, home.Close()) }()
	uid, err := strconv.Atoi(fields[2])
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(fields[3])
	if err != nil {
		return err
	}
	own := func(file *os.File) error {
		if os.Geteuid() != 0 {
			return nil
		}
		return file.Chown(uid, gid)
	}
	if err := home.Mkdir(".ssh", 0o700); err == nil {
		if err := ownEmpty(home, ".ssh", own); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	text, err := readKeys(home, fields)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var keys strings.Builder
	for line := range strings.Lines(text) {
		if _, _, found := cutKey(line, key); found {
			keys.WriteString(with)
			with = ""
			continue
		}
		keys.WriteString(strings.TrimSuffix(line, "\n") + "\n")
	}
	keys.WriteString(with)

	temporary := authorizedKeys + ".tofa"
	if err := home.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := home.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, keys.String())
	if err = errors.Join(err, own(file), file.Sync(), file.Close()); err != nil {
		return errors.Join(err, home.Remove(temporary))
	}
	if err := home.Rename(temporary, authorizedKeys); err != nil {
		return err
	}
	// SELinux only lets the server read the files that have the right label.
	if _, err := output(root, "restorecon", "-R", filepath.Join(fields[5], ".ssh")); err != nil && !errors.Is(err, exec.ErrNotFound) && root == "/" {
		return err
	}
	return nil
}

// ownEmpty gives its owner to a directory that was just made. The user can already
// have put another one there, which stays as it is.
func ownEmpty(home *os.Root, name string, own func(*os.File) error) (err error) {
	directory, err := openDirectory(home, name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	if _, err := directory.Readdirnames(1); !errors.Is(err, io.EOF) {
		return errors.Join(err, errReplaced)
	}
	return own(directory)
}

// Removable is always true: a key that is no longer declared opens nothing.
func (AuthorizedKey) Removable(bool) bool { return true }

// Delete removes the key.
func (k AuthorizedKey) Delete(root, id string) error {
	if existing, err := k.Read(root, id); err != nil || existing == nil {
		return err
	}
	user, key, _ := strings.Cut(id, " ")
	return changeKeys(root, user, key, "")
}
