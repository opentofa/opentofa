// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/version"
)

const (
	savedStackKind   = "tofa stack plan"
	savedStackFormat = 1
)

// SavedStack is the plan of the units of a stack in a file. Each unit has its own plan,
// with the guarantees of any saved plan. One that could not be planned is there too:
// nothing is done for it.
type SavedStack struct {
	Kind   string    `json:"kind"`
	Format int       `json:"format"`
	MadeAt time.Time `json:"made_at"`
	// Version is the one of the tofa that made it.
	Version string `json:"tofa_version"`
	// Options tell which plan was made of the units.
	Options Options `json:"options,omitzero"`
	// Clear tells that the stack keeps its states in clear, and Sealed that the file
	// that was read is encrypted.
	Clear  bool `json:"clear,omitempty"`
	Sealed bool `json:"-"`
	// Units are the units in their order, each one after those that it waits for.
	Units []*SavedUnit `json:"units"`
}

// SavedUnit is the plan of a unit.
type SavedUnit struct {
	Name string `json:"name"`
	// DependsOn holds the names of the units that it depends on.
	DependsOn []string `json:"depends_on,omitempty"`
	// Plan is nil when there is nothing to remove, or when the unit could not be
	// planned, which Reason then explains.
	Plan   *Saved `json:"plan,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Home, Bucket and State tell where the state is, and its sum, when there is no plan
	// to tell it.
	Home   string        `json:"home,omitempty"`
	Bucket *state.Bucket `json:"bucket,omitempty"`
	State  string        `json:"state,omitempty"`
	// Read is what the plan takes from the units that it depends on, by name.
	Read map[string]SavedRead `json:"read,omitempty"`
}

// SavedRead holds the outputs of a unit that the plan of another one uses.
type SavedRead struct {
	// Names are those of the outputs, unless All tells that any one counts.
	Names []string `json:"names,omitempty"`
	All   bool     `json:"all,omitempty"`
	// Outputs are their values when the plan was made.
	Outputs map[string]*state.Output `json:"outputs,omitempty"`
}

// NewSavedStack returns the plan of units, to keep in a file or to describe.
func NewSavedStack(units []*SavedUnit, options Options, inClear bool) *SavedStack {
	return &SavedStack{Kind: savedStackKind, Format: savedStackFormat, MadeAt: time.Now().UTC().Truncate(time.Second), Version: version.Version, Options: options, Clear: inClear, Units: units}
}

// Write puts the plan in a file, as the one of a configuration.
func (s *SavedStack) Write(path, keyFile string) (keyCreated bool, err error) {
	return writeSaved(path, keyFile, s.Clear, s)
}

// Text shows the plan of the unit as it was shown.
func (u *SavedUnit) Text() string {
	switch {
	case u.Plan != nil:
		return u.Plan.Text
	case u.Reason != "":
		return "Not planned: " + u.Reason + ".\n"
	default:
		return "Nothing to remove.\n"
	}
}

// Place returns where the state is: the directory next to which it is, and its bucket,
// nil for this computer.
func (u *SavedUnit) Place() (home string, bucket *state.Bucket) {
	if u.Plan != nil {
		return u.Plan.Home, u.Plan.Bucket
	}
	return u.Home, u.Bucket
}

// Describe returns the plan as JSON, without what must not be shown.
func (s *SavedStack) Describe() ([]byte, error) {
	type unitDescription struct {
		Name      string   `json:"name"`
		DependsOn []string `json:"depends_on,omitempty"`
		// Reason tells why there is no plan.
		Reason string          `json:"reason,omitempty"`
		Plan   json.RawMessage `json:"plan"`
	}
	shown := struct {
		Format  int               `json:"format"`
		Version string            `json:"tofa_version"`
		MadeAt  time.Time         `json:"made_at"`
		Destroy bool              `json:"destroy,omitempty"`
		Units   []unitDescription `json:"units"`
	}{describedFormat, s.Version, s.MadeAt, s.Options.Destroy, []unitDescription{}}
	for _, unit := range s.Units {
		one := unitDescription{Name: unit.Name, DependsOn: unit.DependsOn, Plan: json.RawMessage("null")}
		if unit.Plan != nil {
			one.Plan = unit.Plan.JSON
		} else {
			one.Reason = cmp.Or(unit.Reason, "nothing to remove")
		}
		shown.Units = append(shown.Units, one)
	}
	return json.Marshal(shown)
}

// CheckState refuses a state that is not the one of when the unit was planned, or left
// out.
func (u *SavedUnit) CheckState(current *state.State) error {
	planned := u.State
	if u.Plan != nil {
		planned = u.Plan.State
	}
	sum, err := current.Sum()
	if err == nil && sum != planned {
		err = fmt.Errorf("the state of unit.%s changed since the plan was made: %w", u.Name, ErrStale)
	}
	return err
}

// CheckRead refuses the outputs of another unit that are not those that the plan was
// made with.
func (u *SavedUnit) CheckRead(name string, now map[string]*state.Output) error {
	read := u.Read[name]
	names := slices.Clone(read.Names)
	if read.All {
		for output := range read.Outputs {
			names = append(names, output)
		}
		for output := range now {
			names = append(names, output)
		}
	}
	slices.Sort(names)
	var different []string
	for _, output := range slices.Compact(names) {
		before, beforeErr := json.Marshal(read.Outputs[output])
		after, afterErr := json.Marshal(now[output])
		if err := errors.Join(beforeErr, afterErr); err != nil {
			return err
		}
		if !bytes.Equal(before, after) {
			different = append(different, output)
		}
	}
	if len(different) > 0 {
		return fmt.Errorf("unit.%s gives something else than when the plan was made (%s), and nothing was done for this one: %w", name, strings.Join(different, ", "), ErrStale)
	}
	return nil
}
