// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/state"
)

// Engine runs the providers of a configuration, each one once. It only checks
// what is declared, unless it has a state to compare it with.
type Engine struct {
	context context.Context
	// cancel kills the providers, even those that are starting.
	cancel  context.CancelFunc
	signals chan os.Signal
	// pipes gets the signals of the writes that nobody reads, which only fail
	// then: the output of the command, or a provider that has just ended.
	pipes chan os.Signal
	// handled is closed once no signal is left to handle.
	handled chan struct{}
	// mutex protects the list of the providers: a signal closes it.
	mutex   sync.Mutex
	running map[string]*provider.Provider
	closed  bool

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
	made       map[string]provider.Object
	generation int
	// applying tells that changes are being made: an interruption then lets
	// those under way end.
	applying, interrupted atomic.Bool
}

var errInterrupted = errors.New("the command is interrupted")

// NewEngine returns an engine without any provider. It must be closed. A signal
// that ends the command closes it first: the providers ignore the interruptions
// and would go on alone.
func NewEngine(ctx context.Context) *Engine {
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{context: ctx, cancel: cancel, running: map[string]*provider.Provider{}, signals: make(chan os.Signal, 1), pipes: make(chan os.Signal, 1), handled: make(chan struct{}),
		configured: map[string]cty.Value{}, sources: map[string]*config.Source{}, objects: map[string]*object{}, made: map[string]provider.Object{}}
	signal.Notify(e.pipes, syscall.SIGPIPE)
	for _, one := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		// A command in the background, or under nohup, goes on.
		if !signal.Ignored(one) {
			signal.Notify(e.signals, one)
		}
	}
	go func() {
		defer close(e.handled)
		received, ok := <-e.signals
		if ok && e.applying.Load() && e.busy() {
			// An object that is being made would be lost.
			e.interrupted.Store(true)
			_, _ = fmt.Fprintln(os.Stderr, "Interrupted: waiting for the changes under way. Interrupt again to stop at once.")
			received, ok = <-e.signals
		}
		if !ok {
			return
		}
		e.cancel()
		e.stop()
		signal.Reset(received)
		// The command ends here, and not with the errors of what was stopped.
		_ = syscall.Kill(os.Getpid(), received.(syscall.Signal))
		time.Sleep(time.Second)
	}()
	return e
}

// Close stops the providers.
func (e *Engine) Close() {
	signal.Stop(e.pipes)
	signal.Stop(e.signals)
	close(e.signals)
	<-e.handled
	e.stop()
	e.cancel()
}

// busy tells whether a provider runs.
func (e *Engine) busy() bool {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return len(e.running) > 0
}

func (e *Engine) stop() {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.closed = true
	list := slices.Collect(maps.Values(e.running))
	each(len(list), func(i int) { list[i].Close() })
	clear(e.running)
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
	if running, ok := e.running[source.Program]; ok {
		return running, nil
	}
	running, err := provider.Start(e.context, source.Program)
	if e.context.Err() != nil {
		if err == nil {
			running.Close()
		}
		return nil, errInterrupted
	}
	if err != nil {
		return nil, err
	}
	e.running[source.Program] = running
	return running, nil
}
