// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/state"
)

// Engine runs the providers of a configuration, each one once. It only checks
// what is declared, unless it has a state to compare it with.
type Engine struct {
	context context.Context
	remote  remoteStates
	tunnels tunnels
	senders senders
	// cancel kills the providers, even those that are starting.
	cancel context.CancelFunc
	// group is what the engine shares with the others of the command. It is its own one
	// when it is alone.
	group *Group
	alone bool
	// mutex protects the list of the providers: a signal closes it.
	mutex   sync.Mutex
	running map[string]*provider.Provider
	closed  bool
	// starting counts the providers that are being sent to a machine: something is
	// there as soon as this starts.
	starting sync.WaitGroup
	// installed finds the published providers.
	installed Installed

	// saved is the state to compare with, nil to only check.
	saved *state.State
	// recall tells to give the objects as they were last, without planning them.
	recall bool
	// values protects what follows. The configurations and the sources are by
	// name of provider, the objects by address.
	values     sync.Mutex
	configured map[string]cty.Value
	sources    map[string]*config.Source
	objects    map[string]*object
	// made holds the objects that have their final value, whose number is the
	// generation.
	made map[string]provider.Object
	data map[string]*dataSource
	// onMachines tells whether the resources of machines that data sources come after
	// are still to be changed. One that was not compared yet is not there.
	onMachines map[string]bool
	// hosts holds, by name of host, the resources of machines that it comes after and that
	// were not compared yet.
	hosts map[string][]string
	// waits holds the names of the hosts that wait for something, compared or not.
	waits      map[string]bool
	generation int
	// before holds the objects that the state had when it was read: the apply changes the
	// state while others are still compared.
	before map[string]*state.Object
	aside  asides
	trust  trust
	// choice tells which hosts count, nil for all, and nothingChosen that none does.
	choice        *Choice
	nothingChosen bool
	// ofUnit tells that the hosts may be those of another unit of a stack.
	ofUnit bool
	// replaced holds the addresses of what is made again although no change needs it.
	replaced []string
	// fromState takes what the state has for what is there.
	fromState bool
	// stale tells what the state lacks of the objects that are left out, by address.
	stale map[string]string
}

// Installed finds the programs of the published providers.
type Installed interface {
	// Program returns the program of a provider, once checked.
	Program(address registry.Address, constraint registry.Constraint) (string, error)
	// ProgramFor returns the one for a platform.
	ProgramFor(address registry.Address, constraint registry.Constraint, platform registry.Platform) (string, error)
}

var errInterrupted = errors.New("the command is interrupted")

// NewEngine returns an engine that runs no provider yet. It must be closed. A signal
// that ends the command closes it first: the providers ignore the interruptions
// and would go on alone.
func NewEngine(ctx context.Context, installed Installed) *Engine {
	e := NewGroup().NewEngine(ctx, installed)
	e.alone = true
	return e
}

func newEngine(ctx context.Context, installed Installed) *Engine {
	ctx, cancel := context.WithCancel(ctx)
	return &Engine{context: ctx, cancel: cancel, installed: installed, running: map[string]*provider.Provider{},
		configured: map[string]cty.Value{}, sources: map[string]*config.Source{}, objects: map[string]*object{}, made: map[string]provider.Object{}, data: map[string]*dataSource{}, onMachines: map[string]bool{}, hosts: map[string][]string{}, waits: map[string]bool{}}
}

// Limit bounds what a plan does at the same time, as the one of a group.
func (e *Engine) Limit(operations int) { e.group.Limit(operations) }

// Close stops the providers, then the tunnels that they use.
func (e *Engine) Close() {
	if e.alone {
		e.group.Close()
	}
	e.stop()
	e.cancel()
	e.group.mutex.Lock()
	defer e.group.mutex.Unlock()
	delete(e.group.engines, e)
}

func (e *Engine) stop() {
	e.mutex.Lock()
	e.closed = true
	list := slices.Collect(maps.Values(e.running))
	clear(e.running)
	e.mutex.Unlock()
	each(len(list), func(i int) { list[i].Close() })
	// Those that were starting see that it is closed.
	e.starting.Wait()
	// The providers no longer need them.
	e.tunnels.close()
}

// engineOf returns the engine of a configuration, nil when it has none.
func engineOf(configuration *config.Config) *Engine {
	engine, _ := configuration.Engine.(*Engine)
	return engine
}

// Provider returns a provider, which it starts the first time.
func (e *Engine) Provider(source *config.Source) (*provider.Provider, error) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.closed {
		return nil, errInterrupted
	}
	program := source.Program
	if source.Published != nil {
		var err error
		if program, err = e.installed.Program(*source.Published, source.Constraint); err != nil {
			return nil, err
		}
	}
	if running, ok := e.running[source.ID()]; ok {
		return running, nil
	}
	running, err := provider.Start(e.context, program)
	if e.context.Err() != nil {
		if err == nil {
			running.Close()
		}
		return nil, errInterrupted
	}
	if err != nil {
		return nil, err
	}
	e.running[source.ID()] = running
	return running, nil
}
