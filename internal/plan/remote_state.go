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
}

// ReadRemoteStates has the engine read the states of other configurations with a
// function. Without it, their outputs are not known.
func (e *Engine) ReadRemoteStates(read func(*config.RemoteState) (map[string]*state.Output, error)) {
	e.remote.read, e.remote.known = read, map[string]map[string]config.RemoteOutput{}
}

// RemoteOutputs returns the outputs of another configuration.
func (e *Engine) RemoteOutputs(source *config.RemoteState) (map[string]config.RemoteOutput, bool, error) {
	e.remote.mutex.Lock()
	defer e.remote.mutex.Unlock()
	if e.remote.read == nil {
		return nil, false, nil
	}
	place := source.Directory
	if source.Backend != nil {
		place = fmt.Sprintf("%q", *source.Backend)
	}
	if outputs, ok := e.remote.known[place]; ok {
		return outputs, true, nil
	}
	saved, err := e.remote.read(source)
	if err != nil {
		return nil, false, err
	}
	outputs := map[string]config.RemoteOutput{}
	for name, output := range saved {
		ty, err := ctyjson.UnmarshalType(output.Type)
		if err != nil {
			return nil, false, fmt.Errorf("output %s: %w", name, err)
		}
		value, err := ctyjson.Unmarshal(output.Value, ty)
		if err != nil {
			return nil, false, fmt.Errorf("output %s: %w", name, err)
		}
		outputs[name] = config.RemoteOutput{Value: value, Sensitive: output.Sensitive}
	}
	e.remote.known[place] = outputs
	return outputs, true, nil
}
