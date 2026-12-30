// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// askedByOption asks to replace an object with an option of the command: nothing is kept in
// the state when the plan is not applied.
const askedByOption = "requested"

// CheckReplaced tells what is wrong with the address of an object to replace.
func CheckReplaced(text string) error {
	address, err := state.ParseAddress(text)
	switch {
	case err != nil:
		return err
	case address.IsModule():
		return fmt.Errorf("%s is a module: only a resource is replaced, or one of its instances", text)
	case address.IsAction():
		return fmt.Errorf("an action has no object to replace. To do it again: tofa run %s", text)
	}
	return nil
}

// Replace has the engine make objects again although no change needs it, by address.
func (e *Engine) Replace(addresses []string) { e.replaced = addresses }

// FromState has the engine take what the state has for what is there: nothing that is managed
// is read before the changes. Each change still checks what it finds on a machine.
func (e *Engine) FromState(only bool) { e.fromState = only }

// find reads an object on its machine, or takes what the state has of it when nothing else is
// to be read. The resource is the one that has the object in the state, nil when none does.
func (p *Plan) find(at place, key string, brought map[string]string, recorded *state.Resource) (*resource.Object, error) {
	if p.engine == nil || !p.engine.fromState || recorded == nil {
		return at.read(key, brought)
	}
	object := &resource.Object{Attributes: maps.Clone(recorded.Attributes), Brought: maps.Clone(recorded.Brought)}
	if sum := digest(recorded); sum != "" {
		content, err := p.store.Content(sum)
		if errors.Is(err, fs.ErrNotExist) {
			// Only its sum is known.
			return at.read(key, brought)
		} else if err != nil {
			return nil, err
		}
		object.Content = append([]byte{}, content...)
	}
	return object, nil
}

func (e *Engine) replaces(address string) bool {
	return e != nil && slices.Contains(e.replaced, address)
}

// checkReplaced refuses to replace what the plan cannot: a mistake in an address would
// otherwise replace nothing without a word. What is declared and not made yet is made.
func (e *Engine) checkReplaced(configuration *config.Config, recorded *state.State) hcl.Diagnostics {
	if e == nil {
		return nil
	}
	var diags hcl.Diagnostics
	for _, address := range e.replaced {
		declared := configuration.Resources[address] != nil
		known := recorded.Resources[address] != nil || recorded.Objects[address] != nil
		var err error
		switch {
		case declared && e.leftOut(address):
			err = fmt.Errorf("%s is to be replaced and is left out by %s", address, e.choice)
		case declared:
		case known:
			err = fmt.Errorf("%s is no longer declared: it can only be removed", address)
		default:
			if err = fmt.Errorf("there is no %s in the configuration nor in the state", address); len(instancesOf(configuration, address)) > 0 {
				err = fmt.Errorf("%s has several instances, choose one: %s", address, strings.Join(instancesOf(configuration, address), ", "))
			}
		}
		if err != nil {
			diags = append(diags, failure("Nothing to replace", err, nil))
		}
	}
	return diags
}

// instancesOf returns the addresses of the instances of a block.
func instancesOf(configuration *config.Config, block string) []string {
	var list []string
	for _, address := range configuration.Order {
		if strings.HasPrefix(address, block+"[") {
			list = append(list, address)
		}
	}
	return list
}

// leftOut tells whether something is left out by the choice.
func (e *Engine) leftOut(address string) bool {
	if e == nil {
		return false
	}
	e.aside.mutex.Lock()
	defer e.aside.mutex.Unlock()
	_, left := e.aside.left[address]
	return left
}
