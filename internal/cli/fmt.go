// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	udiff "github.com/aymanbagabas/go-udiff"
	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

const (
	// standardInput is the path that stands for the standard input.
	standardInput     = "-"
	standardInputName = "<stdin>"
)

// formatter writes files in the canonical format, or tells which ones are not.
type formatter struct {
	check, diff    bool
	stdout, stderr io.Writer
	// different counts the files that are not in the canonical format.
	different int
}

// format writes the configuration files of its arguments in the canonical
// format. It only reads their syntax: it needs no value and no key.
func format(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("fmt")
	f := &formatter{stdout: stdout, stderr: stderr}
	flags.BoolVar(&f.check, "check")
	flags.BoolVar(&f.diff, "diff")
	recursive := flags.Bool("recursive", false)
	code, ok := parse(flags, args, stdout, stderr)
	targets := flags.Args()
	switch {
	case !ok:
		return code
	case len(targets) == 0:
		targets = []string{"."}
	case slices.Contains(targets, standardInput):
		if len(targets) > 1 || *recursive {
			return usageError(stderr, "fmt reads the standard input alone, without a path or -recursive")
		}
		return f.end(f.standardInput(stdin))
	}

	// Without a cache, nothing is in it.
	cache, _ := registry.CacheDir("")
	var paths []string
	for _, target := range targets {
		found, err := config.ToFormat(target, *recursive, cache)
		if err != nil {
			return failure(stderr, err)
		}
		for _, path := range found {
			if !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	// A file that cannot be formatted does not keep the others from it.
	for _, path := range paths {
		if one := f.file(path); one != ExitOK {
			code = one
		}
	}
	return f.end(code)
}

// end returns the exit code of the command, given the one of its files.
func (f *formatter) end(code int) int {
	if !f.check || f.different == 0 {
		return code
	}
	count := "1 file is"
	if f.different > 1 {
		count = fmt.Sprintf("%d files are", f.different)
	}
	return failure(f.stderr, errors.New(count+" not in the canonical format, which tofa fmt gives"))
}

func (f *formatter) standardInput(stdin io.Reader) int {
	text, err := io.ReadAll(stdin)
	if err != nil {
		return failure(f.stderr, err)
	}
	formatted, code := f.compare(standardInputName, text)
	if code != ExitOK || f.check || f.diff {
		return code
	}
	return printTo(f.stdout, string(formatted))
}

func (f *formatter) file(path string) int {
	info, err := os.Stat(path)
	if err != nil {
		return failure(f.stderr, err)
	}
	if !info.Mode().IsRegular() {
		return failure(f.stderr, fmt.Errorf("%s is not a regular file", path))
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return failure(f.stderr, err)
	}
	formatted, code := f.compare(path, text)
	if code != ExitOK || f.check || f.diff || bytes.Equal(text, formatted) {
		return code
	}
	if err = writable(path); err == nil {
		err = replaceFile(path, string(formatted))
	}
	if err != nil {
		return failure(f.stderr, err)
	}
	return printTo(f.stdout, path+"\n")
}

// compare formats a text and, if the options ask for it, shows what differs.
func (f *formatter) compare(path string, text []byte) ([]byte, int) {
	formatted, diags := config.Format(text, path)
	if diags.HasErrors() {
		return nil, report(f.stderr, &config.Config{Files: map[string]*hcl.File{path: {Bytes: text}}}, diags)
	}
	if bytes.Equal(text, formatted) {
		return formatted, ExitOK
	}
	f.different++
	switch {
	case f.diff:
		return formatted, printTo(f.stdout, udiff.Unified(path, path, string(text), string(formatted)))
	case f.check:
		return formatted, printTo(f.stdout, path+"\n")
	}
	return formatted, ExitOK
}

// writable returns an error for a file that is protected: replacing it would
// not need the right to write in it.
func writable(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return file.Close()
}
