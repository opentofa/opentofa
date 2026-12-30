// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	configurationRoot = "/etc"
	// unitsRoot is where the units of the machine itself are.
	unitsRoot = configurationRoot + "/systemd/system"

	// maxSurveyed is the size of the largest file that a survey offers.
	maxSurveyed = 256 * 1024
	// maxFound is the number of things that a survey can give.
	maxFound = 500
)

// Unreadable is the problem of what only another user can read.
const Unreadable = "it cannot be read"

// Survey is what a package has on a machine, once somebody has configured it.
type Survey struct {
	Version string
	// Parts are the packages made with this one and that it needs: a
	// distribution may split a program into several packages.
	Parts []string `json:",omitempty"`
	// Units are the names of the units of systemd that the packages bring, and
	// that can start with the machine.
	Units []string `json:",omitempty"`
	// Found holds the changed configuration files and what was added next to
	// them, sorted by path.
	Found []Found `json:",omitempty"`
	// Truncated tells that there was more to find.
	Truncated bool `json:",omitempty"`
}

// Found is a file, a directory or a link of a machine.
type Found struct {
	// Type is the type of the resource that manages it.
	Type string
	Path string
	// Attributes are those of the resource. There are none with a problem.
	Attributes map[string]string `json:",omitempty"`
	// Added tells that it does not come from a package.
	Added bool `json:",omitempty"`
	// Secret tells why a file may hold a secret, empty when it does not.
	Secret string `json:",omitempty"`
	// LineEnd tells that a file ends with one line break, and not more.
	LineEnd bool `json:",omitempty"`
	// Problem tells why no resource can manage it, empty when one can.
	Problem string `json:",omitempty"`
}

// fileStatus tells what became of a configuration file since its installation.
type fileStatus int

const (
	unchanged fileStatus = iota
	changed
	missing
	unreadable
)

// surveyor looks at the files of some packages.
type surveyor struct {
	root string
	// parts are the names of the packages.
	parts map[string]bool
	// owners holds the packages that have each path.
	owners map[string][]string
	// walked and added are the directories and the paths already handled.
	walked map[string]bool
	added  map[string]bool
	survey *Survey
}

// Survey looks for what a package has on a machine, nil when it is not
// installed. It only reads.
func (Package) Survey(root, name string) (*Survey, error) {
	manager, err := managerOf(root)
	if err != nil {
		return nil, err
	}
	version, err := manager.version(root, name)
	if err != nil || version == "" {
		return nil, err
	}
	parts, err := manager.parts(root, bareName(name))
	if err != nil {
		return nil, err
	}
	s := &surveyor{root: root, parts: map[string]bool{bareName(name): true}, walked: map[string]bool{}, added: map[string]bool{}, survey: &Survey{Version: version, Parts: parts}}
	for _, part := range parts {
		s.parts[part] = true
	}
	if s.owners, err = manager.owners(root); err != nil {
		return nil, err
	}
	status, err := manager.configuration(root, slices.Sorted(maps.Keys(s.parts))...)
	if err != nil {
		return nil, err
	}
	for _, file := range slices.Sorted(maps.Keys(status)) {
		switch status[file] {
		case unchanged:
		case missing:
			s.problem("file", file, "it was removed from the machine")
		default:
			s.add(file)
		}
	}
	s.survey.Units = s.units()
	for _, directory := range s.directories() {
		s.walk(directory)
	}
	for _, unit := range s.survey.Units {
		// What the machine changes in a unit of a package.
		for _, changes := range []string{unitsRoot + "/" + unit, unitsRoot + "/" + unit + ".d"} {
			if info, err := lstat(s.root, changes); err == nil && info.Mode()&fs.ModeSymlink == 0 && s.owners[changes] == nil {
				s.add(changes)
			}
		}
	}
	slices.SortFunc(s.survey.Found, func(a, b Found) int { return strings.Compare(a.Path, b.Path) })
	return s.survey, nil
}

// surveyed tells whether the owners of a path matter: it is a configuration, or a
// unit of systemd.
func surveyed(path string) bool {
	return strings.HasPrefix(path, configurationRoot+"/") || isUnit(path)
}

func isUnit(path string) bool {
	switch filepath.Dir(path) {
	case "/usr/lib/systemd/system", "/lib/systemd/system", unitsRoot:
	default:
		return false
	}
	switch filepath.Ext(path) {
	case ".service", ".socket", ".timer", ".path":
		return validUnit.MatchString(filepath.Base(path))
	}
	return false
}

func (s *surveyor) inside(path string) string { return filepath.Join(s.root, path) }

// ours tells whether some of the owners of a path are the packages, and whether
// all are.
func (s *surveyor) ours(path string) (some, all bool) {
	all = true
	for _, owner := range s.owners[path] {
		some = some || s.parts[owner]
		all = all && s.parts[owner]
	}
	return some, some && all
}

// installable is the section of the units that can start with the machine.
var installable = regexp.MustCompile(`(?m)^\s*\[Install\]`)

// units returns the units of the packages, without their other names, nor those
// that others start when they need them. The instances of a template replace it.
func (s *surveyor) units() []string {
	names := map[string]bool{}
	for path := range s.owners {
		if some, _ := s.ours(path); !some || !isUnit(path) {
			continue
		}
		if info, err := os.Lstat(s.inside(path)); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		if text, err := readRegular(s.root, path); err == nil && !installable.Match(text) {
			continue
		}
		name := filepath.Base(path)
		template, suffix, ok := strings.Cut(name, "@.")
		if !ok {
			names[name] = true
			continue
		}
		if running(s.root) != nil {
			continue
		}
		// A machine without systemd has none: reading the others tells it.
		list, _ := output(s.root, "systemctl", "list-units", "--all", "--full", "--plain", "--no-legend", "--", template+"@*."+suffix)
		for line := range strings.Lines(list) {
			if fields := strings.Fields(line); len(fields) > 0 && strings.HasPrefix(fields[0], template+"@") && validUnit.MatchString(fields[0]) {
				names[fields[0]] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// directories returns the configuration directories that belong to the packages
// and not to the whole machine, as /etc/default does.
func (s *surveyor) directories() []string {
	// How many paths each package has under each directory of /etc.
	counts := map[string]map[string]int{}
	for path, owners := range s.owners {
		top := topOf(path)
		if top == path || top == "" {
			continue
		}
		if counts[top] == nil {
			counts[top] = map[string]int{}
		}
		for _, owner := range owners {
			counts[top][owner]++
		}
	}
	var list []string
	for path := range s.owners {
		if topOf(path) == "" {
			continue
		}
		some, all := s.ours(path)
		if !some || !all && (path != topOf(path) || !s.named(path, counts[path])) {
			continue
		}
		if info, err := os.Lstat(s.inside(path)); err == nil && info.IsDir() {
			list = append(list, path)
		}
	}
	slices.Sort(list)
	return list
}

// named tells whether a directory that others also use has the name of one of the
// packages, and more files of theirs than of any other one: as /etc/ssh, where
// other packages put a file.
func (s *surveyor) named(path string, counts map[string]int) bool {
	base, ours, most := filepath.Base(path), 0, 0
	for owner, count := range counts {
		if s.parts[owner] {
			ours += count
		} else {
			most = max(most, count)
		}
	}
	return len(base) > 2 && ours > most && slices.ContainsFunc(slices.Collect(maps.Keys(s.parts)), func(name string) bool { return strings.Contains(name, base) })
}

// topOf returns the directory of /etc that holds a path, empty when it is
// somewhere else.
func topOf(path string) string {
	inside, ok := strings.CutPrefix(path, configurationRoot+"/")
	if !ok {
		return ""
	}
	first, _, _ := strings.Cut(inside, "/")
	return configurationRoot + "/" + first
}

// walk adds what a directory holds and that no package brings. It follows no
// link.
func (s *surveyor) walk(directory string) {
	if s.walked[directory] || s.full() {
		return
	}
	s.walked[directory] = true
	entries, err := s.entries(directory)
	if err != nil {
		s.problem("directory", directory, "its content cannot be read")
		return
	}
	for _, entry := range entries {
		path := directory + "/" + entry.Name()
		some, _ := s.ours(path)
		switch {
		case s.owners[path] == nil && isEnablement(path, entry):
		case s.owners[path] == nil:
			s.add(path)
		case some && entry.IsDir():
			s.walk(path)
		}
	}
}

// entries returns what is in a directory, and not where a link in its place leads.
func (s *surveyor) entries(path string) ([]fs.DirEntry, error) {
	parent, name, err := place(s.root, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	directory, err := openDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	entries, err := directory.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

// isEnablement tells whether systemd made a path when a unit was enabled: a link
// among the units or in the directory of what starts one, or this directory.
func isEnablement(path string, entry fs.DirEntry) bool {
	units := func(directory string) bool {
		return directory == unitsRoot || directory == configurationRoot+"/systemd/user"
	}
	starts := func(path string) bool {
		suffix := filepath.Ext(path)
		return units(filepath.Dir(path)) && (suffix == ".wants" || suffix == ".requires")
	}
	if entry.Type()&fs.ModeSymlink != 0 {
		return units(filepath.Dir(path)) || starts(filepath.Dir(path))
	}
	return starts(path)
}

func (s *surveyor) full() bool {
	s.survey.Truncated = s.survey.Truncated || len(s.survey.Found) >= maxFound
	return s.survey.Truncated
}

func (s *surveyor) problem(kind, path, text string) {
	if !s.full() {
		s.survey.Found = append(s.survey.Found, Found{Type: kind, Path: strings.ToValidUTF8(path, "\uFFFD"), Added: s.owners[path] == nil, Problem: text})
	}
}

// leftover is the end of the names of the files that a package manager, or an
// editor, puts aside.
var leftover = regexp.MustCompile(`(\.dpkg-[a-z]+|\.ucf-[a-z]+|\.rpm(new|save|orig)|\.pac(new|save|orig)(\.\d+)?|~|\.sw[a-p])$`)

// add describes a path, and what is in it.
func (s *surveyor) add(path string) {
	if s.added[path] || s.full() {
		return
	}
	s.added[path] = true
	info, err := lstat(s.root, path)
	if err != nil {
		s.problem("file", path, Unreadable)
		return
	}
	kind := "file"
	switch {
	case info.IsDir():
		kind = "directory"
	case info.Mode()&fs.ModeSymlink != 0:
		kind = "symlink"
	}
	switch {
	case !utf8.ValidString(path):
		s.problem(kind, path, "its name is not text")
		return
	case leftover.MatchString(path):
		s.problem(kind, path, "it is a copy that a package manager or an editor left")
		return
	}
	found := Found{Type: kind, Path: path, Added: s.owners[path] == nil}
	switch kind {
	case "file":
		if !info.Mode().IsRegular() {
			s.problem(kind, path, "it is a special file")
			return
		}
		if info.Size() > maxSurveyed {
			s.problem(kind, path, "it is too large")
			return
		}
		content, err := readRegular(s.root, path)
		switch {
		case err != nil:
			s.problem(kind, path, Unreadable)
			return
		case !utf8.Valid(content) || bytes.ContainsRune(content, 0):
			s.problem(kind, path, "it is not a text")
			return
		}
		found.LineEnd = bytes.HasSuffix(content, []byte("\n")) && !bytes.HasSuffix(content, []byte("\n\n"))
		if found.Secret = LooksSecret(path, content); !s.public(path, info) {
			found.Secret = "others cannot read it on the machine"
		}
		found.Attributes = map[string]string{"path": path, "mode": octal(info.Mode())}
	case "directory":
		found.Attributes = map[string]string{"path": path, "mode": octal(info.Mode())}
	case "symlink":
		link, err := Symlink{}.Read(s.root, path)
		if err != nil || link == nil {
			s.problem(kind, path, Unreadable)
			return
		}
		if !utf8.ValidString(link.Attributes["target"]) {
			s.problem(kind, path, "its target is not text")
			return
		}
		found.Attributes = link.Attributes
	}
	if kind != "symlink" {
		if found.Attributes, err = withOwner(s.root, info, found.Attributes); err != nil {
			s.problem(kind, path, "its owner is not known")
			return
		}
	}
	s.survey.Found = append(s.survey.Found, found)
	if kind == "directory" {
		s.walk(path)
	}
}

// public tells whether every user of the machine can read a file.
func (s *surveyor) public(path string, info fs.FileInfo) bool {
	if info.Mode()&0o004 == 0 {
		return false
	}
	for directory := filepath.Dir(path); directory != "/"; directory = filepath.Dir(directory) {
		if info, err := os.Stat(s.inside(directory)); err != nil || info.Mode()&0o001 == 0 {
			return false
		}
	}
	return true
}

// readRegular reads a file, and not what a link would name in its place.
func readRegular(root, path string) (content []byte, err error) {
	file, err := openFile(root, path)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, fs.ErrNotExist
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, maxSurveyed+1))
}

// statusOf tells whether a configuration file still has the sum of its package,
// empty when the package gives none.
func statusOf(root, path, sum string) fileStatus {
	info, err := lstat(root, path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return missing
	case err != nil:
		return unreadable
	case !info.Mode().IsRegular() && sum == "":
		return unchanged
	case !info.Mode().IsRegular():
		return changed
	}
	var actual hash.Hash
	switch len(sum) {
	case 2 * md5.Size:
		actual = md5.New()
	case 2 * sha256.Size:
		actual = sha256.New()
	default:
		// What the package does not bring was made on the machine.
		return changed
	}
	file, err := openFile(root, path)
	if err != nil || file == nil {
		return unreadable
	}
	defer func() { _ = file.Close() }()
	if _, err := io.Copy(actual, file); err != nil {
		return unreadable
	}
	if hex.EncodeToString(actual.Sum(nil)) != sum {
		return changed
	}
	return unchanged
}

// partsOf returns the packages that one needs, directly or not, among those that
// are made from the same source.
func partsOf(name string, sources map[string]string, needs map[string][]string) []string {
	found := map[string]bool{name: true}
	for left := []string{name}; len(left) > 0; left = left[1:] {
		for _, other := range needs[left[0]] {
			if source, installed := sources[other]; installed && source == sources[name] && !found[other] {
				found[other] = true
				left = append(left, other)
			}
		}
	}
	delete(found, name)
	return slices.Sorted(maps.Keys(found))
}
