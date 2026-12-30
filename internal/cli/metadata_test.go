// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
)

func TestMetadataFunctions(t *testing.T) {
	stdout, _ := run(t, ExitOK, "", "metadata", "functions", "-json")
	got := decoded[struct {
		Format    int
		Functions map[string]struct {
			ReturnType json.RawMessage `json:"return_type"`
			Parameters []struct {
				Name string
				Type json.RawMessage
			}
			Variadic *struct{ Type json.RawMessage } `json:"variadic_parameter"`
		} `json:"function_signatures"`
	}](t, stdout)
	if got.Format != 1 || len(got.Functions) != len(config.Functions()) {
		t.Errorf("got the format %d and %d functions, want them all", got.Format, len(got.Functions))
	}
	if join := got.Functions["join"]; string(join.ReturnType) != `"string"` || len(join.Parameters) != 1 || join.Parameters[0].Name != "separator" || join.Variadic == nil {
		t.Errorf("join: got %+v", join)
	}
	// Its parameter is an expression, which has no type.
	if can := got.Functions["can"]; string(can.ReturnType) != `"bool"` || string(can.Parameters[0].Type) != `"dynamic"` {
		t.Errorf("can: got %+v", can)
	}
	run(t, ExitUsage, "", "metadata", "functions", "extra")
	_, stderr := run(t, ExitUsage, "", "metadata")
	wantContains(t, stderr, "metadata needs one of its subcommands: functions")
}
