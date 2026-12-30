// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Command man writes the manual pages of tofa in a directory, which it empties of
// its former pages. It is not released: make man runs it.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/opentofa/opentofa/internal/cli"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: man DIR")
		os.Exit(2)
	}
	if err := write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "man:", err)
		os.Exit(1)
	}
}

func write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	former, err := filepath.Glob(filepath.Join(dir, "tofa*.1"))
	if err != nil {
		return err
	}
	for _, path := range former {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	for name, page := range cli.ManPages() {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(page), 0o644); err != nil {
			return err
		}
	}
	return nil
}
