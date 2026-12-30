// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Command licenses writes the licences and the notices of the code of others
// that a program contains, that of the programs it embeds included. What the
// program contains is read in the program itself. It fails when a licence is
// missing or is not one of those that accepted.go lists. It runs in the
// directory of the module of the program and downloads nothing.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: licenses PROGRAM FILE")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintf(os.Stderr, "licenses: %s:\n%v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func run(program, file string) error {
	// A file of a former run must not pass for the one of this program.
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := os.ReadFile(program)
	if err != nil {
		return err
	}
	list := &inventory{components: map[string]*component{}}
	if err := list.add(data); err != nil {
		return err
	}
	text, err := list.write()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, text, 0o644)
}
