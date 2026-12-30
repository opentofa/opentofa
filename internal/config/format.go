// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

// Format returns a configuration file in the canonical format. Only the spaces
// change: a text that is not valid, or that would not read the same, is an error.
func Format(text []byte, path string) ([]byte, hcl.Diagnostics) {
	if _, diags := hclsyntax.ParseConfig(text, path, hcl.InitialPos); diags.HasErrors() {
		return nil, diags
	}
	formatted := hclwrite.Format(text)
	if !sameTokens(text, formatted) {
		return nil, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Cannot format the file",
			Detail:   "Formatting " + path + " would change more than its spaces.",
		}}
	}
	return formatted, nil
}

// sameTokens tells whether two texts only differ by the spaces between their
// tokens.
func sameTokens(a, b []byte) bool {
	// The mistakes are those that the parser reports.
	before, _ := hclsyntax.LexConfig(a, "", hcl.InitialPos)
	after, _ := hclsyntax.LexConfig(b, "", hcl.InitialPos)
	return slices.EqualFunc(before, after, func(a, b hclsyntax.Token) bool {
		return a.Type == b.Type && bytes.Equal(a.Bytes, b.Bytes)
	})
}

// ToFormat returns the paths of the files to format for a path: a configuration
// file or one of values, or those of a directory and of its tests. When it is recursive, those of
// its subdirectories are there too, but for the hidden ones and the links. What
// is in the cache belongs to others: it is left out.
func ToFormat(path string, recursive bool, cache string) ([]string, error) {
	if inside(cache, path) {
		return nil, fmt.Errorf("%s is in the cache of tofa: its files are not to be changed", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if !isFormatted(filepath.Base(path)) {
			return nil, fmt.Errorf("%s is not a configuration file: its name must end with %s or %s and not start with a dot", path, Extension, ValuesExtension)
		}
		return []string{path}, nil
	}
	paths, err := toFormatIn(path, true, recursive, cache)
	if err == nil && len(paths) == 0 {
		err = fmt.Errorf("the directory %s has no %s nor %s file", path, Extension, ValuesExtension)
	}
	return paths, err
}

// isFormatted tells whether a file has a canonical format: the configuration, and the values of
// the variables.
func isFormatted(name string) bool {
	return isConfiguration(name) || name[0] != '.' && filepath.Ext(name) == ValuesExtension
}

func toFormatIn(dir string, tests, recursive bool, cache string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)
		var found []string
		switch {
		case name[0] == '.' || inside(cache, path):
		case entry.IsDir() && recursive:
			found, err = toFormatIn(path, true, true, cache)
		case tests && name == TestDirectory && isDirectory(path):
			found, err = toFormatIn(path, false, false, cache)
		case !entry.IsDir() && isFormatted(name):
			found = []string{path}
		}
		if err != nil {
			return nil, err
		}
		paths = append(paths, found...)
	}
	return paths, nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// inside tells whether a path leads into a directory, through links too.
func inside(dir, path string) bool {
	if dir == "" {
		return false
	}
	follow := func(path string) string {
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		if followed, err := filepath.EvalSymlinks(path); err == nil {
			path = followed
		}
		return path
	}
	return within(follow(dir), follow(path))
}
