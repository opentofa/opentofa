// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/state"
)

// showState writes the state as JSON, without what must not be shown.
func showState(from source, stdout, stderr io.Writer) int {
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	if err := hide(recorded); err != nil {
		return failure(stderr, err)
	}
	text, err := json.MarshalIndent(recorded, "", "  ")
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text)+"\n")
}

// hide removes from a state what must not be shown.
func hide(recorded *state.State) error {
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
			return fmt.Errorf("%s: %w", address, err)
		}
	}
	for _, output := range recorded.Outputs {
		if output.Sensitive {
			output.Value, output.Type = json.RawMessage(`"sensitive"`), json.RawMessage(`"string"`)
		}
	}
	return nil
}
