// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// moduleStep comes before the name of a module in an address.
const moduleStep = "module"

// Address is the address of a resource, of an action or of a module, with or without
// the key of an instance.
type Address struct {
	text string
	// kind is the type of the resource, "module" for a module.
	kind string
	// keyed tells that it ends with the key of an instance.
	keyed bool
}

func (a Address) String() string { return a.text }

// IsModule tells that it is the address of a module, and IsAction the one of an action.
func (a Address) IsModule() bool { return a.kind == moduleStep }

// IsAction tells that it is the address of an action.
func (a Address) IsAction() bool { return strings.HasPrefix(a.kind, "action.") }

// Names tells whether an address is this one, one of its instances or something that this
// module has.
func (a Address) Names(address string) bool {
	_, ok := a.rest(address)
	return ok
}

// ParseAddress reads an address such as file.motd, module.web or
// module.web["a"].file.motd[0].
func ParseAddress(text string) (Address, error) {
	wrong := fmt.Errorf("%q is not the address of a resource or of a module, such as file.motd, file.motd[0] or module.web[\"a\"]", text)
	steps, ok := steps(text)
	if !ok {
		return Address{}, wrong
	}
	for len(steps) > 2 && steps[0] == moduleStep {
		steps = steps[2:]
	}
	if len(steps) > 0 && steps[0] == "action" && len(steps) == 3 {
		steps = []string{"action." + steps[1], steps[2]}
	}
	if len(steps) != 2 || strings.Contains(steps[0], "[") {
		return Address{}, wrong
	}
	return Address{text: text, kind: steps[0], keyed: strings.HasSuffix(text, "]")}, nil
}

// steps cuts an address at its dots, except those of the keys.
func steps(text string) (list []string, ok bool) {
	start, inKey, inText := 0, false, false
	for i := 0; i < len(text); i++ {
		switch one := text[i]; {
		case inText && one == '\\':
			i++
		case one == '"':
			if !inKey {
				return nil, false
			}
			inText = !inText
		case inText:
		case one == '[' && !inKey && i > start:
			inKey = true
		case one == ']' && inKey:
			if inKey = false; i+1 < len(text) && text[i+1] != '.' {
				return nil, false
			}
		case one == '.' && !inKey:
			list, start = append(list, text[start:i]), i+1
		case one == '[' || one == ']' || one == ' ' || one == '/':
			return nil, false
		}
	}
	list = append(list, text[start:])
	return list, !inKey && !inText && !slices.Contains(list, "")
}

// rest returns what comes after an address in the one of something that it names:
// itself, one of its instances or what a module has.
func (a Address) rest(address string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(address, a.text)
	return rest, ok && (rest == "" || rest[0] == '[' && !a.keyed || rest[0] == '.' && a.kind == moduleStep)
}

// Addresses returns the addresses of what the state manages, sorted.
func (s *State) Addresses() []string {
	return slices.Sorted(maps.Keys(s.addresses()))
}

func (s *State) addresses() map[string]bool {
	all := map[string]bool{}
	for address := range s.Resources {
		all[address] = true
	}
	for address := range s.Objects {
		all[address] = true
	}
	return all
}

// Named returns the addresses of what a name means, sorted: a resource with its
// instances, what a module has, or what is on a host, such as host.web1.
func (s *State) Named(name string) []string {
	parsed, err := ParseAddress(name)
	return slices.DeleteFunc(s.Addresses(), func(address string) bool {
		if resource := s.Resources[address]; resource != nil && name == "host."+resource.Host || name == address {
			return false
		}
		_, named := parsed.rest(address)
		return err != nil || !named
	})
}

// Moved is the change of an address.
type Moved struct{ From, To string }

// Move gives another address to a resource, to its instances, to an action or to all
// that a module has. What refers to them follows. Nothing changes after an error.
func (s *State) Move(from, to string) ([]Moved, error) {
	source, err := ParseAddress(from)
	if err != nil {
		return nil, err
	}
	target, err := ParseAddress(to)
	if err != nil {
		return nil, err
	}
	switch {
	case (source.kind == moduleStep) != (target.kind == moduleStep):
		return nil, fmt.Errorf("%s and %s are not of the same kind: a module only moves to the address of a module, and a resource to the one of a resource", from, to)
	case source.kind != target.kind:
		return nil, fmt.Errorf("a %s cannot become a %s: the type stays the same", source.kind, target.kind)
	}
	all := s.addresses()
	for address := range s.Actions {
		all[address] = true
	}
	for address := range s.Pending {
		all[address] = true
	}
	for address := range s.Undo {
		all[address] = true
	}
	moves := map[string]string{}
	var list []Moved
	for _, address := range slices.Sorted(maps.Keys(all)) {
		// The former object of a resource follows it.
		plain, mark, former := strings.Cut(address, " (")
		rest, ok := source.rest(plain)
		if !ok {
			continue
		}
		if strings.HasPrefix(rest, "[") && target.keyed {
			return nil, fmt.Errorf("%s has several instances: name the one that becomes %s", from, to)
		}
		if moves[address] = to + rest; former {
			moves[address] += " (" + mark
		}
		list = append(list, Moved{address, moves[address]})
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("nothing in the state is %s", from)
	}
	if from == to {
		return nil, fmt.Errorf("%s is already in the state", to)
	}
	// Two things must not get mixed, even when their instances have other keys.
	for _, address := range slices.Sorted(maps.Keys(all)) {
		if _, named := target.rest(address); named && moves[address] == "" {
			return nil, fmt.Errorf("%s is already in the state", address)
		}
	}
	s.rename(moves)
	s.moved = append(s.moved, list...)
	return list, nil
}

// rename changes addresses everywhere in the state.
func (s *State) rename(moves map[string]string) {
	s.Resources, s.Objects = renamed(s.Resources, moves), renamed(s.Objects, moves)
	s.Actions, s.Pending, s.Undo = renamed(s.Actions, moves), renamed(s.Pending, moves), renamed(s.Undo, moves)
	follow := func(list []string) {
		for i, address := range list {
			if to, ok := moves[address]; ok {
				list[i] = to
				defer slices.Sort(list)
			}
		}
	}
	for _, one := range s.Resources {
		follow(one.DependsOn)
	}
	for _, one := range s.Objects {
		follow(one.DependsOn)
	}
	for _, one := range s.Actions {
		follow(one.DependsOn)
		follow(one.Triggers)
	}
}

func renamed[V any](list map[string]V, moves map[string]string) map[string]V {
	if list == nil {
		return nil
	}
	after := map[string]V{}
	for address, one := range list {
		if to, ok := moves[address]; ok {
			address = to
		}
		after[address] = one
	}
	return after
}
