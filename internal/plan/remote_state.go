// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"sync"

	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

// remoteStates reads the outputs of other configurations, each state once: a
// command works on the same values from its start to its end.
type remoteStates struct {
	mutex sync.Mutex
	read  func(*config.RemoteState) (map[string]*state.Output, error)
	known map[string]map[string]config.RemoteOutput
	// saved holds the outputs as they were read.
	saved map[string]map[string]*state.Output
}

// remotePlace names the place of a remote state.
func remotePlace(source *config.RemoteState) string {
	if source.Unit != "" {
		return "unit." + source.Unit
	}
	if source.Backend != nil {
		return fmt.Sprintf("%q", *source.Backend)
	}
	return source.Directory
}

// ReadRemoteStates has the engine read the states of other configurations with a
// function. Without it, their outputs are not known.
func (e *Engine) ReadRemoteStates(read func(*config.RemoteState) (map[string]*state.Output, error)) {
	e.remote.read, e.remote.known = read, map[string]map[string]config.RemoteOutput{}
	e.remote.saved = map[string]map[string]*state.Output{}
}

// RemoteOutputs returns the outputs of another configuration.
func (e *Engine) RemoteOutputs(source *config.RemoteState) (map[string]config.RemoteOutput, bool, error) {
	e.remote.mutex.Lock()
	defer e.remote.mutex.Unlock()
	if e.remote.read == nil {
		return nil, false, nil
	}
	place := remotePlace(source)
	if outputs, ok := e.remote.known[place]; ok {
		return outputs, true, nil
	}
	saved, err := e.remote.read(source)
	if err != nil {
		return nil, false, err
	}
	outputs, err := OutputValues(saved)
	if err != nil {
		return nil, false, err
	}
	e.remote.known[place], e.remote.saved[place] = outputs, saved
	return outputs, true, nil
}

// OutputValues returns the outputs of a state as values.
func OutputValues(saved map[string]*state.Output) (map[string]config.RemoteOutput, error) {
	outputs := map[string]config.RemoteOutput{}
	for name, output := range saved {
		ty, err := ctyjson.UnmarshalType(output.Type)
		if err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		value, err := ctyjson.Unmarshal(output.Value, ty)
		if err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		outputs[name] = config.RemoteOutput{Value: value, Sensitive: output.Sensitive}
	}
	return outputs, nil
}
