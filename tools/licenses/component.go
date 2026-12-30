// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
)

// own is the licence of this project, which its archives have in LICENSE.
const own = "MIT"

// goLicenses is where the licence of Go is: in its directory, or where the
// package of Arch Linux puts it.
var goLicenses = []string{"$GOROOT/LICENSE", "/usr/share/licenses/go/LICENSE"}

// component is code of others with its own licence: the Go standard library,
// a module, or a package copied into this repository.
type component struct {
	name, version, source string
	programs              []string
	licenses              []string // the SPDX identifiers
	texts                 []text
	refused               []string // the fingerprints that are not accepted
}

// text is a licence or a notice to give with the program.
type text struct {
	origin, content string
}

// addPackage records the component of a package, with its licences the first
// time, and the notices that its files have on their own.
func (l *inventory) addPackage(pkg goPackage, program string, info *debug.BuildInfo, revision string) error {
	identifiers, notices, err := readSources(pkg)
	if err != nil {
		return err
	}
	c := component{}
	root := pkg.Dir
	switch {
	case pkg.Standard:
		c.name = "Go standard library"
		c.version, _, _ = strings.Cut(strings.TrimPrefix(info.GoVersion, "go"), "-")
		c.source = "https://go.dev/dl/go" + c.version + ".src.tar.gz"
	case pkg.Module == nil:
		return fmt.Errorf("%s has no module", pkg.ImportPath)
	case pkg.Module.Main:
		if len(notices) == 0 && !slices.ContainsFunc(identifiers, func(id string) bool { return id != own }) {
			return nil
		}
		if revision == "" {
			return fmt.Errorf("%s is copied code, and the program does not tell its commit, thus where its source is", pkg.ImportPath)
		}
		c.name = pkg.ImportPath
		c.source = "https://" + pkg.Module.Path + "/tree/" + revision + strings.TrimPrefix(pkg.ImportPath, pkg.Module.Path)
	default:
		c.name, c.version = pkg.Module.Path, pkg.Module.Version
		c.source = "https://proxy.golang.org/" + escape(c.name) + "/@v/" + escape(c.version) + ".zip"
		root = pkg.Module.Dir
	}

	known := l.components[c.name]
	if known == nil {
		known = &c
		l.components[c.name] = known
		if pkg.Standard {
			err = c.addGoLicense()
		} else {
			err = c.addTexts(root, "", pkg.Module.Main)
		}
	}
	errs := []error{err}
	if pkg.Standard && strings.HasPrefix(pkg.ImportPath, "vendor/") {
		errs = append(errs, known.addVendored(pkg))
	}
	if !slices.Contains(known.programs, program) {
		known.programs = append(known.programs, program)
	}
	for _, notice := range notices {
		errs = append(errs, known.addText(notice))
	}
	for _, id := range identifiers {
		// A refused text, already told, may be the one of this licence.
		if len(known.refused) == 0 && !slices.Contains(known.licenses, id) {
			errs = append(errs, fmt.Errorf("%s: a file of %s is under %s, a licence whose text was not found", known, pkg.ImportPath, id))
		}
	}
	return errors.Join(errs...)
}

func (c *component) String() string { return strings.TrimSpace(c.name + " " + c.version) }

func (c *component) addGoLicense() error {
	root, err := goCommand(nil, "env", "GOROOT")
	if err != nil {
		return err
	}
	for _, file := range goLicenses {
		content, err := os.ReadFile(strings.Replace(file, "$GOROOT", strings.TrimSpace(string(root)), 1))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		return c.addText(text{"LICENSE", string(content)})
	}
	return fmt.Errorf("%s: no licence found in %s", c, strings.Join(goLicenses, " nor "))
}

// addVendored adds the licences of a module that the standard library has.
func (c *component) addVendored(pkg goPackage) error {
	parts := strings.Split(pkg.ImportPath, "/")
	if len(parts) < 4 {
		return fmt.Errorf("%s: %s is not in a module", c, pkg.ImportPath)
	}
	module := strings.Join(parts[:4], "/")
	dir := strings.TrimSuffix(filepath.ToSlash(pkg.Dir), strings.TrimPrefix(pkg.ImportPath, module))
	return c.addTexts(dir, module+"/", true)
}

var (
	legalName  = regexp.MustCompile(`(?i)licen[cs]e|copying|copyright|notice|patents`)
	sourceName = regexp.MustCompile(`(?i)\.(go|s|c|h|proto|py|sh|js|html|tmpl|json|ya?ml|toml)$`)
	noticeName = regexp.MustCompile(`(?i)^notice`)
)

// addTexts adds the licences and notices of a directory, and of those below
// unless it is flat. One licence at least must be in the directory itself.
func (c *component) addTexts(dir, prefix string, flat bool) error {
	var errs []error
	found := false
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != dir && (flat || strings.HasPrefix(name, ".") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		legal := legalName.MatchString(name) || strings.EqualFold(filepath.Base(filepath.Dir(path)), "LICENSES")
		if !legal || sourceName.MatchString(name) {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		t := text{prefix + filepath.ToSlash(relative), string(content)}
		if noticeName.MatchString(name) {
			// A notice completes a licence and is given as it is.
			c.keep(t)
			return nil
		}
		if err := c.addText(t); err != nil {
			errs = append(errs, err)
		}
		if filepath.Dir(path) == filepath.Clean(dir) && accepted[fingerprint(t.content)] != patentGrant {
			found = true
		}
		return nil
	})
	errs = append(errs, err)
	if !found {
		errs = append(errs, fmt.Errorf("%s: no licence found in %s", c, dir))
	}
	return errors.Join(errs...)
}

// addText adds a text that must be an accepted licence.
func (c *component) addText(t text) error {
	sum := fingerprint(t.content)
	id, ok := accepted[sum]
	if !ok {
		if slices.Contains(c.refused, sum) {
			return nil
		}
		c.refused = append(c.refused, sum)
		return fmt.Errorf("%s: the text of %s is not an accepted licence; read it and, if its terms suit this project, add its fingerprint %s to tools/licenses/accepted.go", c, t.origin, sum)
	}
	if id != patentGrant {
		for part := range strings.SplitSeq(id, " AND ") {
			if !slices.Contains(c.licenses, part) {
				c.licenses = append(c.licenses, part)
			}
		}
	}
	c.keep(t)
	return nil
}

func (c *component) keep(t text) {
	t.content = tidy(t.content)
	if !slices.ContainsFunc(c.texts, func(other text) bool { return other.content == t.content }) {
		c.texts = append(c.texts, t)
	}
}

// tidy removes what differs between two copies of a text without a meaning.
func tidy(content string) string {
	lines := strings.Split(content, "\n")
	for i := range lines {
		lines[i] = strings.TrimRightFunc(lines[i], unicode.IsSpace)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// escape writes a module path or a version as the module proxies want it.
func escape(s string) string {
	var escaped strings.Builder
	for _, r := range s {
		if unicode.IsUpper(r) {
			escaped.WriteByte('!')
		}
		escaped.WriteRune(unicode.ToLower(r))
	}
	return escaped.String()
}
