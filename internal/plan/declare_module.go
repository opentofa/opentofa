// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
)

// contentsDirectory holds the contents of the files, in a module.
const contentsDirectory = "files"

// WriteModule writes the declarations as a module, in a directory that does not
// exist, with the contents of the files next to them. The source is the path of
// the directory from the configuration. It returns the call of the module.
func (d *Discovery) WriteModule(dir, source string) (call string, err error) {
	if d.Empty() {
		return "", errors.New("there is nothing to declare")
	}
	module := d.moduleName(filepath.Base(dir))
	// The caller gives the hidden values with variables of its own.
	d.name(func(one *declaration) bool { return one.secret != "" && d.used("var."+one.variable()) })

	contents := map[string]string{}
	var main, variables, given strings.Builder
	main.WriteString(d.header())
	fmt.Fprintf(&variables, "variable \"host\" {\n  description = %s\n  type = host\n}\n", quoted("Machine that has what is declared."))
	fmt.Fprintf(&given, "module %q {\n  source = %s\n  host = host.%s\n", module, quoted(source), d.sought.Host)
	hidden := ""
	for _, one := range d.declarations {
		content := ""
		switch {
		case one.secret != "":
			variables.WriteString("\n" + one.declareVariable())
			hidden += "\n" + one.declareVariable()
			fmt.Fprintf(&given, "  %[1]s = var.%[1]s\n", one.variable())
		case one.typeName == "file":
			name := contentPath(one.key)
			contents[name] = one.content
			content = "file(" + quoted(name) + ")"
		}
		main.WriteString("\n" + d.declare(one, "var.host", content))
	}
	main.WriteString(d.footer())
	contents["main.hcl"] = string(hclwrite.Format([]byte(main.String())))
	contents["variables.hcl"] = string(hclwrite.Format([]byte(variables.String())))

	// It fails when there is already something, even a link.
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeInside(dir, contents); err != nil {
		return "", errors.Join(err, os.RemoveAll(dir))
	}
	given.WriteString("}\n")
	return string(hclwrite.Format([]byte(given.String() + hidden))), nil
}

func (d *Discovery) moduleName(base string) string {
	name := identifier(base)
	for _, candidate := range []string{name, name + "_" + identifier(d.sought.Host)} {
		if !d.used("module." + candidate) {
			return candidate
		}
	}
	sum := sha256.Sum256([]byte(d.sought.Host))
	return name + "_" + hex.EncodeToString(sum[:4])
}

// writeInside writes new files in a directory, and never out of it.
func writeInside(dir string, contents map[string]string) (err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	for name, content := range contents {
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = file.WriteString(content)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return nil
}

var (
	notInPath = regexp.MustCompile(`[^A-Za-z0-9._@+=-]`)
	onlyDots  = regexp.MustCompile(`^\.*$`)
)

// maxPathPart is the size of the longest name that is kept as it is.
const maxPathPart = 200

// contentPath returns where the content of a file of the machine goes. A part of
// its path that has something unusual gets another name, which stays unique.
func contentPath(from string) string {
	parts := []string{contentsDirectory}
	for part := range strings.SplitSeq(strings.TrimPrefix(from, "/"), "/") {
		name := notInPath.ReplaceAllString(part, "_")
		if name != part || onlyDots.MatchString(part) || len(part) > maxPathPart {
			sum := sha256.Sum256([]byte(part))
			name = strings.TrimLeft(name[:min(len(name), maxPathPart)], ".") + "_" + hex.EncodeToString(sum[:4])
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, "/")
}
