// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// Snapshot is all that the evaluation of a configuration read: its files, those
// of its modules, and the values of its variables. It gives the same
// configuration again without them.
type Snapshot struct {
	// Dir is the directory of the configuration, as it was given.
	Dir string `json:"dir"`
	// Inputs holds the values given to the variables, those of the environment
	// included.
	Inputs map[string]string `json:"inputs"`
	// Values holds the values given with their type.
	Values map[string]json.RawMessage `json:"values,omitempty"`
	// Lists holds the paths of the configuration files, by directory.
	Lists map[string][]string `json:"lists"`
	// Files holds the configuration files by path.
	Files map[string][]byte `json:"files"`
	// Texts holds the files that functions read, by directory and path.
	Texts map[string]string `json:"texts"`
	// Modules holds the names of the files of the remote modules, by what their
	// source asks for.
	Modules map[string]string `json:"modules,omitempty"`
}

// Snapshot returns what was read to evaluate the configuration.
func (c *Config) Snapshot() (*Snapshot, error) {
	c.parser.mutex.Lock()
	defer c.parser.mutex.Unlock()
	snapshot := &Snapshot{Dir: c.dir, Inputs: maps.Clone(c.inputs), Lists: maps.Clone(c.parser.lists), Files: map[string][]byte{}, Texts: maps.Clone(c.parser.texts)}
	if len(c.parser.entered) > 0 {
		snapshot.Modules = maps.Clone(c.parser.entered)
	}
	for _, paths := range snapshot.Lists {
		for _, path := range paths {
			snapshot.Files[path] = c.parser.Files()[path].Bytes
		}
	}
	for name, given := range c.values {
		value, _ := given.Value.UnmarkDeep()
		text, err := ctyjson.Marshal(value, cty.DynamicPseudoType)
		if err != nil {
			return nil, fmt.Errorf("var.%s: %w", name, err)
		}
		if snapshot.Values == nil {
			snapshot.Values = map[string]json.RawMessage{}
		}
		snapshot.Values[name] = text
	}
	return snapshot, nil
}

// Load evaluates the configuration again. It reads no file, and no variable of
// the environment.
func (s *Snapshot) Load(engine Engine) (*Config, hcl.Diagnostics) {
	values := map[string]Given{}
	for name, text := range s.Values {
		value, err := ctyjson.Unmarshal(text, cty.DynamicPseudoType)
		if err != nil {
			return &Config{}, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid saved plan", Detail: "The value of var." + name + " cannot be read."}}
		}
		values[name] = Given{Value: value}
	}
	return evaluate(s.reader(), s.Dir, s.Inputs, values, engine)
}

// Requirements returns the published providers that the configuration needs.
func (s *Snapshot) Requirements() (*Requirements, hcl.Diagnostics) {
	return readRequirements(s.reader(), s.Dir, nil)
}

func (s *Snapshot) reader() *reader {
	r := newReader()
	r.saved = s
	return r
}

// errNotSaved is the error of a file that the snapshot does not have.
func errNotSaved(path string) error {
	return fmt.Errorf("%s is not in the saved plan", path)
}

func notSaved(path string) hcl.Diagnostics {
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Missing file", Detail: errNotSaved(path).Error() + "."}}
}
