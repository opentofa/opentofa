// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"encoding/json"
	"maps"
	"slices"
)

// known is what the history compares of something that a state has.
type known struct {
	host, text string
	tainted    bool
}

// Edited tells what another version of a state changes to it, for the history: the
// addresses and no value. What only follows, such as a dependency that has another
// address, is left out.
func (s *State) Edited(next *State) ([]EntryChange, error) {
	before, err := s.known()
	if err != nil {
		return nil, err
	}
	after, err := next.known()
	if err != nil {
		return nil, err
	}
	var changes []EntryChange
	for _, one := range next.moved {
		changes = append(changes, EntryChange{Address: one.To, Former: one.From, Host: after[one.To].host, Action: "rename"})
		delete(before, one.From)
		delete(after, one.To)
	}
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, address := range slices.Sorted(maps.Keys(all)) {
		was, had := before[address]
		is, has := after[address]
		change := EntryChange{Address: address, Host: all[address].host}
		switch {
		case !has:
			change.Action = "forget"
		case !had:
			change.Action = "adopt"
		case was.tainted && !is.tainted:
			change.Action = "untaint"
		case is.tainted && !was.tainted:
			change.Action = "taint"
		case was.text != is.text:
			change.Action = "refresh"
		default:
			continue
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// known returns what a state has, by address.
func (s *State) known() (map[string]known, error) {
	all := map[string]known{}
	add := func(address, host string, tainted bool, value any) error {
		text, err := json.Marshal(value)
		all[address] = known{host: host, text: string(text), tainted: tainted}
		return err
	}
	for address, one := range s.Resources {
		alone := *one
		alone.DependsOn, alone.Tainted = nil, false
		if err := add(address, one.Host, one.Tainted, alone); err != nil {
			return nil, err
		}
	}
	for address, one := range s.Objects {
		alone := *one
		alone.DependsOn, alone.Tainted, alone.Unfinished = nil, false, false
		if err := add(address, "", one.Tainted || one.Unfinished, alone); err != nil {
			return nil, err
		}
	}
	for address, one := range s.Actions {
		alone := *one
		alone.DependsOn, alone.Triggers = nil, nil
		if err := add(address, one.Host, false, alone); err != nil {
			return nil, err
		}
	}
	for name, one := range s.Outputs {
		if err := add("output."+name, "", false, one); err != nil {
			return nil, err
		}
	}
	for name := range s.UnfinishedHosts {
		// The next apply starts with it.
		all["host."+name] = known{host: name}
	}
	return all, nil
}
