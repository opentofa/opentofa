// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"io"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/version"
)

// jsonHeader starts what other programs read. The format only grows when what they
// read has another meaning or is gone, not when there is more of it.
type jsonHeader struct {
	Format int `json:"format"`
	// Version is the one of tofa.
	Version string `json:"tofa_version"`
}

func newJSONHeader() jsonHeader { return jsonHeader{Format: 1, Version: version.Version} }

// printJSON writes a value as indented JSON.
func printJSON(stdout, stderr io.Writer, value any) int {
	text, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text)+"\n")
}

// describeConfiguration writes what the files of a directory declare.
func describeConfiguration(dir string, stdout, stderr io.Writer) int {
	described, files, diags := config.Describe(dir)
	if code := report(stderr, &config.Config{Files: files}, diags); code != ExitOK {
		return code
	}
	return printJSON(stdout, stderr, struct {
		jsonHeader
		*config.Description
	}{newJSONHeader(), described})
}
