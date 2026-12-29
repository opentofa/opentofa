// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
)

// Engine runs the providers of a configuration, each one once. It checks the
// objects they manage without reading or changing any.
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
}

var errInterrupted = errors.New("the command is interrupted")

// NewEngine returns an engine without any provider. It must be closed. A signal
// that ends the command closes it first: the providers ignore the interruptions
// and would go on alone.
func NewEngine(ctx context.Context) *Engine {
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{context: ctx, cancel: cancel, running: map[string]*provider.Provider{}, signals: make(chan os.Signal, 1), pipes: make(chan os.Signal, 1), handled: make(chan struct{})}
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

func (e *Engine) stop() {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.closed = true
	list := slices.Collect(maps.Values(e.running))
	each(len(list), func(i int) { list[i].Close() })
	clear(e.running)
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

// Configure does nothing: a provider without configuration checks a
// declaration, without reaching what it manages.
func (e *Engine) Configure(*config.Source, cty.Value) hcl.Diagnostics { return nil }

// Value checks what is declared, and returns the object with its computed
// values unknown.
func (e *Engine) Value(resource *config.Resource) (cty.Value, hcl.Diagnostics) {
	running, err := e.Provider(resource.Provider)
	if err != nil {
		return cty.DynamicVal, hcl.Diagnostics{failure("Cannot start a provider", err, resource.Range.Ptr())}
	}
	diags := running.Validate(e.context, resource.Type, resource.Declared)
	return running.Resources[resource.Type].Unknown(resource.Declared), diags
}
