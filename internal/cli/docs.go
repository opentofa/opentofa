// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"

	"github.com/opentofa/opentofa/internal/config"
)

// showDocs writes the documentation of the module of a directory, without
// starting a provider or reaching any host.
func showDocs(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("docs"), args, stdout, stderr)
	if !ok {
		return code
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "docs has no -var: it needs no value")
	}
	docs, diags := config.ReadDocs(from.dir)
	if diags.HasErrors() {
		return report(stderr, &config.Config{Files: docs.Files}, diags)
	}
	return printTo(stdout, markdown(docs))
}
