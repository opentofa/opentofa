// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

// show writes the state as JSON, without what must not be shown.
func show(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("show")
	asJSON := flags.Bool("json", false)
	if code, ok := parseArguments(flags, args, 0, 0, "", stdout, stderr); !ok {
		return code
	}
	if !*asJSON {
		return usageError(stderr, "show needs -json, to show the state")
	}
	saved, _, err := store(".")
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	// What undoes a change has the content of files.
	recorded.Salt, recorded.Undo = nil, nil
	for _, resource := range recorded.Resources {
		if resource.Sensitive {
			for i := range resource.Versions {
				resource.Versions[i].SHA256 = "sensitive"
			}
		}
	}
	for address, object := range recorded.Objects {
		if err := object.Hide(); err != nil {
			return failure(stderr, fmt.Errorf("%s: %w", address, err))
		}
	}
	for _, output := range recorded.Outputs {
		if output.Sensitive {
			output.Value, output.Type = json.RawMessage(`"sensitive"`), json.RawMessage(`"string"`)
		}
	}
	text, err := json.MarshalIndent(recorded, "", "  ")
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text)+"\n")
}
