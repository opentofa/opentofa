// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var validRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Repository is a source of packages of apt or dnf. Its content is the public
// key that signs them.
type Repository struct{}

// Key returns the attribute that identifies a repository.
func (Repository) Key() string { return "name" }

// Arguments returns the arguments of a repository.
func (Repository) Arguments() map[string]Argument {
	return map[string]Argument{
		"name": {Required: true, Check: func(value string) string {
			if !validRepository.MatchString(value) {
				return "The name has letters, digits, - and _."
			}
			return ""
		}},
		"url": {Required: true, Text: true, Check: func(value string) string {
			if !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") || strings.ContainsAny(value, " \t\r\n") {
				return "The address of a repository starts with https:// or http://."
			}
			return ""
		}},
		"key": {Required: true, Content: true, Text: true, Check: func(value string) string {
			if !strings.Contains(value, "-----BEGIN PGP PUBLIC KEY BLOCK-----") {
				return "The key is the text of a public PGP key, which starts with -----BEGIN PGP PUBLIC KEY BLOCK-----."
			}
			return ""
		}},
		"suites":     {List: true, Check: checkWords},
		"components": {List: true, Check: checkWords},
	}
}

// checkWords refuses what would end the line of a list in the file of a
// repository, and start another field there.
func checkWords(value string) string {
	if strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return "An element of the list has no space and no line break."
	}
	return ""
}

// Object returns the repository that the arguments describe.
func (Repository) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: copySet(arguments, map[string]string{"suites": "", "components": ""}, "name", "url", "suites", "components"),
		Content:    []byte(strings.TrimSpace(arguments["key"]) + "\n"),
	}
}

// repositoryFiles are the two files of a repository, for a package manager.
type repositoryFiles struct {
	source, key string
	write       func(a map[string]string, key string) (string, error)
	read        func(fields map[string]string) (url, suites, components string)
	separator   string
}

func filesOf(root, name string) (*repositoryFiles, error) {
	manager, err := managerOf(root)
	if err != nil {
		return nil, err
	}
	switch manager.(type) {
	case apt:
		return &repositoryFiles{
			source: "/etc/apt/sources.list.d/" + name + ".sources", key: "/etc/apt/keyrings/" + name + ".asc", separator: ":",
			write: aptSource,
			read: func(f map[string]string) (string, string, string) {
				return f["URIs"], sortedWords(f["Suites"]), sortedWords(f["Components"])
			},
		}, nil
	case dnf:
		return &repositoryFiles{
			source: "/etc/yum.repos.d/" + name + ".repo", key: "/etc/pki/rpm-gpg/RPM-GPG-KEY-" + name, separator: "=",
			write: dnfSource,
			read:  func(f map[string]string) (string, string, string) { return f["baseurl"], "", "" },
		}, nil
	}
	return nil, errors.New("the repositories of apt and of dnf are managed, not those of this machine")
}

func sortedWords(text string) string {
	words := strings.Fields(text)
	slices.Sort(words)
	return strings.Join(words, ",")
}

func aptSource(a map[string]string, key string) (string, error) {
	if a["suites"] == "" {
		return "", errors.New("a repository of apt has suites")
	}
	text := "# Managed by tofa.\nTypes: deb\nURIs: " + a["url"] + "\nSuites: " + strings.ReplaceAll(a["suites"], ",", " ") + "\n"
	if a["components"] != "" {
		text += "Components: " + strings.ReplaceAll(a["components"], ",", " ") + "\n"
	}
	return text + "Signed-By: " + key + "\n", nil
}

func dnfSource(a map[string]string, key string) (string, error) {
	if a["suites"] != "" || a["components"] != "" {
		return "", errors.New("a repository of dnf has neither suites nor components")
	}
	return "# Managed by tofa.\n[" + a["name"] + "]\nname=" + a["name"] + "\nbaseurl=" + a["url"] +
		"\nenabled=1\ngpgcheck=1\ngpgkey=file://" + key + "\n", nil
}

// Read returns the repository with a name, nil when there is none.
func (Repository) Read(root, name string) (*Object, error) {
	files, err := filesOf(root, name)
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(filepath.Join(root, files.source))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(filepath.Join(root, files.key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	fields := map[string]string{}
	for line := range strings.Lines(string(text)) {
		if field, value, ok := strings.Cut(strings.TrimSpace(line), files.separator); ok {
			fields[strings.TrimSpace(field)] = strings.TrimSpace(value)
		}
	}
	url, suites, components := files.read(fields)
	return &Object{
		Attributes: map[string]string{"name": name, "url": url, "suites": suites, "components": components},
		Content:    append([]byte{}, key...),
	}, nil
}

// Write adds the repository, or changes it.
func (Repository) Write(root string, object *Object) error {
	files, err := filesOf(root, object.Attributes["name"])
	if err != nil {
		return err
	}
	source, err := files.write(object.Attributes, files.key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(files.key)), 0o755); err != nil {
		return err
	}
	if err := writeSystemFile(root, files.key, string(object.Content)); err != nil {
		return err
	}
	if err := writeSystemFile(root, files.source, source); err != nil {
		return err
	}
	listsChanged(root)
	return nil
}

// listsChanged makes the next installation update the lists of packages again.
func listsChanged(root string) {
	updated.Lock()
	defer updated.Unlock()
	delete(updated.roots, root)
}

// Removable tells that a repository that was already there is kept.
func (Repository) Removable(adopted bool) bool { return !adopted }

// Delete removes the repository. The packages that come from it stay.
func (Repository) Delete(root, name string) error {
	files, err := filesOf(root, name)
	if err != nil {
		return err
	}
	listsChanged(root)
	return errors.Join(File{}.Delete(root, files.source), File{}.Delete(root, files.key))
}
