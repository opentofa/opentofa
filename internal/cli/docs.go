// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/opentofa/opentofa/internal/config"
)

// The lines of a README.md between which the documentation is written.
const (
	docsBegin = "<!-- BEGIN_TOFA_DOCS -->"
	docsEnd   = "<!-- END_TOFA_DOCS -->"
)

// showDocs writes the documentation of the module of a directory, without
// starting a provider or reaching any host.
func showDocs(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("docs")
	write := flags.Bool("write", false)
	check := flags.Bool("check", false)
	asJSON := flags.Bool("json", false)
	from, code, ok := parseSource(flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if from.unitName != "" {
		return usageError(stderr, "docs has no -unit: run it in the directory of the source of the unit, with -chdir")
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "docs has no -var: it needs no value")
	}
	if *write && *check {
		return usageError(stderr, "docs has -write or -check, not both")
	}
	if *asJSON && (*write || *check) {
		return usageError(stderr, "docs writes Markdown in README.md: it has no -json with -write or -check")
	}
	if *asJSON {
		return describeConfiguration(from.dir, stdout, stderr)
	}
	docs, diags := config.ReadDocs(from.dir)
	if diags.HasErrors() {
		return report(stderr, &config.Config{Files: docs.Files}, diags)
	}
	text := markdown(docs)
	if !*write && !*check {
		return printTo(stdout, text)
	}

	path := filepath.Join(from.dir, "README.md")
	current, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return failure(stderr, err)
	}
	if missing {
		if *check {
			return failure(stderr, fmt.Errorf("%s is missing: tofa docs -write creates it", path))
		}
		if err := createReadme(path, text); err != nil {
			return failure(stderr, err)
		}
		return printTo(stdout, path+" is created.\n")
	}
	updated, err := insertDocs(string(current), text)
	switch {
	case err != nil:
		return failure(stderr, fmt.Errorf("%s %w", path, err))
	case updated == string(current):
		return printTo(stdout, path+" is up to date.\n")
	case *check:
		return failure(stderr, fmt.Errorf("%s is out of date: tofa docs -write updates it", path))
	}
	if err := replaceFile(path, updated); err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, path+" is updated.\n")
}

// insertDocs replaces what is between the markers of a text and keeps the rest.
// Without exactly one of each, in order, nothing tells where the documentation
// goes: it is an error.
func insertDocs(text, docs string) (string, error) {
	begins, ends := 0, 0
	// The documentation goes from start to end.
	offset, start, end := 0, 0, 0
	docs = "\n" + docs + "\n"
	for line := range strings.Lines(text) {
		switch strings.TrimRight(line, " \t\r\n") {
		case docsBegin:
			begins++
			start = offset + len(line)
			if strings.HasSuffix(line, "\r\n") {
				docs = strings.ReplaceAll(docs, "\n", "\r\n")
			}
		case docsEnd:
			ends++
			end = offset
		}
		offset += len(line)
	}
	if begins != 1 || ends != 1 || end < start {
		return "", fmt.Errorf("is left as it is. It needs these two lines once, in this order, where the documentation goes:\n%s\n%s", docsBegin, docsEnd)
	}
	return text[:start] + docs + text[end:], nil
}

// createReadme writes a file that does not exist, with the name of the
// directory as its title.
func createReadme(path, docs string) (err error) {
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(file, "# %s\n\n%s\n\n%s\n%s\n", prose(filepath.Base(dir)), docsBegin, docs, docsEnd)
	return errors.Join(err, file.Close())
}

// replaceFile replaces the content of a file at once: a failure leaves the
// former one. The file keeps its permissions, and a link stays one.
func replaceFile(path, content string) (err error) {
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".tofa-docs-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(temporary.Name())
		}
	}()
	_, err = temporary.WriteString(content)
	if err = errors.Join(err, temporary.Chmod(info.Mode().Perm()), temporary.Sync(), temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
