// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	backupsName = "backups"
	// maxBackups is the number of former states that are kept.
	maxBackups = 10
)

var (
	// ErrOlder reports a state that is older than the one it would replace.
	ErrOlder = errors.New("the state that is there is newer")
	// ErrUnrelated reports a state that is not another version of the one it would
	// replace.
	ErrUnrelated = errors.New("the state that is there is the one of something else")
)

// Export returns a state as the store keeps it: encrypted, unless the store writes in
// clear. The state must come from the store.
func (s *Store) Export(state *State) ([]byte, error) { return s.encode(state) }

// Parse reads a state that Export returned, or one in clear, that its user vouches for.
// The name is for the messages.
func (s *Store) Parse(name string, text []byte) (*State, error) {
	other := &Store{files: localFiles(""), keyFile: s.keyFile}
	if isSealed(text) {
		var err error
		if text, err = other.open(name, text); err != nil {
			return nil, err
		}
	}
	state, err := other.decode(name, text)
	if err != nil {
		return nil, err
	}
	if err := state.check(name); err != nil {
		return nil, err
	}
	return state, nil
}

// check refuses a state written by hand that has no meaning.
func (s *State) check(name string) error {
	for address, one := range s.Resources {
		if one == nil || one.Type == "" || one.Attributes == nil || s.Objects[address] != nil {
			return fmt.Errorf("%s: %s is not a resource", name, address)
		}
	}
	for address, one := range s.Objects {
		if one == nil || one.Type == "" || one.Provider == "" || len(one.Value) == 0 {
			return fmt.Errorf("%s: %s is not an object of a provider", name, address)
		}
	}
	for address, one := range s.Actions {
		if one == nil {
			return fmt.Errorf("%s: %s is not an action", name, address)
		}
	}
	for output, one := range s.Outputs {
		if one == nil || len(one.Value) == 0 || len(one.Type) == 0 {
			return fmt.Errorf("%s: %s is not an output", name, output)
		}
	}
	return nil
}

// Clone returns a copy of a state that shares nothing with it.
func (s *State) Clone() (*State, error) {
	text, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	copied := &State{}
	err = json.Unmarshal(text, copied)
	return copied, err
}

// Backup keeps a copy of a state on this computer, before it is changed by hand. The
// last ones are kept, in the form of the store. It returns the path of the copy, empty
// when there is no state yet.
func (s *Store) Backup(state *State) (path string, err error) {
	if state.Serial == 0 {
		return "", nil
	}
	text, err := s.Export(state)
	if err != nil {
		return "", err
	}
	here, extension := localFiles(s.dir), "age"
	if s.inClear {
		extension = "json"
	}
	name := fmt.Sprintf("%s/%s-%d.%s", backupsName, time.Now().UTC().Format("20060102T150405.000"), state.Serial, extension)
	if err := here.write(name, text); err != nil {
		return "", err
	}
	names, err := here.list(backupsName)
	if err != nil {
		return "", err
	}
	slices.Sort(names)
	for _, old := range names[:max(0, len(names)-maxBackups)] {
		if err := here.remove(old); err != nil {
			return "", err
		}
	}
	return here.path(name), nil
}

// CanBecome tells why a state should not be replaced by another one: it is older, or it
// has nothing in common with it.
func (s *State) CanBecome(next *State) error {
	switch {
	case s.Serial == 0:
	case len(s.Salt) > 0 && len(next.Salt) > 0 && !bytes.Equal(s.Salt, next.Salt):
		return ErrUnrelated
	case next.Serial < s.Serial:
		return ErrOlder
	}
	return nil
}

// Become replaces all that a state has by what another one has. Its number only grows:
// what was planned with either of them is no longer right.
func (s *State) Become(next *State) {
	serial := max(s.Serial, next.Serial)
	*s = *next
	s.Serial = serial
}
