// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// showCurrent writes the state for a program, or for a person.
func showCurrent(from source, asJSON bool, stdout, stderr io.Writer) int {
	recorded, err := readFor(from)
	if err != nil {
		return failure(stderr, err)
	}
	if asJSON {
		if err := hide(recorded, viewOf(stdout).sensitive); err != nil {
			return failure(stderr, err)
		}
		return printJSON(stdout, stderr, recorded)
	}
	if recorded.Serial == 0 {
		return printTo(stdout, "There is no state yet: nothing was applied.\n")
	}
	for _, address := range recorded.Addresses() {
		text, err := plan.ShowManaged(recorded, address, viewOf(stdout).sensitive)
		if err != nil {
			return failure(stderr, err)
		}
		if code := printTo(stdout, text+"\n"); code != ExitOK {
			return code
		}
	}
	if len(recorded.Outputs) == 0 {
		return ExitOK
	}
	if code := printTo(stdout, paint(stdout, bold, "Outputs:\n")); code != ExitOK {
		return code
	}
	if err := plan.ShowOutputs(stdout, recorded.Outputs, viewOf(stdout).sensitive); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}

// hide removes from a state what must not be shown. What only tofa uses is never there.
func hide(recorded *state.State, reveals bool) error {
	// What undoes a change has the content of files.
	recorded.Salt, recorded.Undo = nil, nil
	if reveals {
		return nil
	}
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
