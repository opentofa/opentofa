// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state"
)

func given(values map[string]string) map[string]*state.Output {
	outputs := map[string]*state.Output{}
	for name, value := range values {
		outputs[name] = &state.Output{Value: json.RawMessage(value), Type: json.RawMessage(`"string"`)}
	}
	return outputs
}

// TestCheckRead refuses the outputs of a unit that changed, when the plan reads them.
func TestCheckRead(t *testing.T) {
	before := given(map[string]string{"a": `"1"`, "b": `"1"`})
	for _, tt := range []struct {
		name string
		read SavedRead
		now  map[string]string
		want string
	}{
		{"the same", SavedRead{All: true, Outputs: before}, map[string]string{"a": `"1"`, "b": `"1"`}, ""},
		{"one that is not read", SavedRead{Names: []string{"a"}, Outputs: given(map[string]string{"a": `"1"`})}, map[string]string{"a": `"1"`, "b": `"2"`}, ""},
		{"one that is read", SavedRead{Names: []string{"a"}, Outputs: given(map[string]string{"a": `"1"`})}, map[string]string{"a": `"2"`}, "(a)"},
		{"one that is gone", SavedRead{Names: []string{"a"}, Outputs: given(map[string]string{"a": `"1"`})}, nil, "(a)"},
		{"any", SavedRead{All: true, Outputs: before}, map[string]string{"a": `"1"`, "b": `"2"`}, "(b)"},
		{"a new one", SavedRead{All: true, Outputs: before}, map[string]string{"a": `"1"`, "b": `"1"`, "c": `"1"`}, "(c)"},
		{"all gone", SavedRead{All: true, Outputs: before}, nil, "(a, b)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			unit := &SavedUnit{Name: "web", Read: map[string]SavedRead{"network": tt.read}}
			err := unit.CheckRead("network", given(tt.now))
			if tt.want == "" && err != nil || tt.want != "" && (!errors.Is(err, ErrStale) || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}
