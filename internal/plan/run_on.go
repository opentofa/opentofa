// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/transport"
)

// Send sends a provider to a machine. The function gives the path of its program
// for the platform of the machine.
type Send func(ctx context.Context, host transport.Host, privileged bool, program func(platform string) (string, error)) (*transport.Provider, error)

// senders holds the providers that run on machines, by name. Each one is sent once,
// when it is first needed.
type senders struct {
	send Send
	// say gets what is being sent, which may take a while.
	say io.Writer

	mutex  sync.Mutex
	placed map[string]*sentProvider
}

// sentProvider is a provider that runs on a machine, as soon as it is needed.
type sentProvider struct {
	placement
	source *config.Source
	value  cty.Value

	once    sync.Once
	running *provider.Provider
	// diags tell why it does not run, which failed tells, and err is its error when it
	// comes from the machine. They are told once.
	diags  hcl.Diagnostics
	failed bool
	err    error
	tried  atomic.Bool
	told   atomic.Bool
}

// try starts the provider, the first time.
func (s *sentProvider) try(e *Engine) {
	s.once.Do(func() {
		s.running, s.diags = e.start(s)
		s.failed = s.diags.HasErrors()
		s.tried.Store(true)
	})
}

// failure returns why the provider does not run on its machine, or no longer does.
func (s *sentProvider) failure() error {
	if s.err != nil || s.running == nil {
		return s.err
	}
	return s.running.Failure()
}

// placement is where a provider runs. The zero value is this computer, as the user
// of the command.
type placement struct {
	host       transport.Host
	privileged bool
}

// SendProviders has the engine send the providers that run on a machine with a
// function, and tell it. Without it, they are as if their machine was not known.
func (e *Engine) SendProviders(send Send, say io.Writer) {
	e.senders.send, e.senders.say, e.senders.placed = send, say, map[string]*sentProvider{}
}

// placementOf returns where a provider runs, false when it is not known yet.
func (e *Engine) placementOf(source *config.Source) (placement, bool) {
	on := source.RunOn
	if on == nil {
		return placement{}, true
	}
	host, known := reach(on.Host)
	if !known || !on.Privileged.IsKnown() || e.senders.send == nil {
		return placement{}, false
	}
	e.trust.meet(on.Host.Name, host)
	privileged := on.Privileged.True()
	if host.Local && (!privileged || os.Geteuid() == 0) {
		return placement{}, true
	}
	return placement{host: host, privileged: privileged}, true
}

// place tells where a provider runs and with which configuration.
func (s *senders) place(source *config.Source, where placement, value cty.Value) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.placed[source.Name] = &sentProvider{placement: where, source: source, value: value}
}

// of returns the provider of a name that runs on a machine, nil for another one.
func (s *senders) of(name string) *sentProvider {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.placed[name]
}

// acting returns the provider that reads and changes objects: the one of the
// machine that it runs on, which is started the first time.
func (e *Engine) acting(source *config.Source) (*provider.Provider, hcl.Diagnostics) {
	sent := e.senders.of(source.Name)
	if sent == nil {
		running, err := e.Provider(source)
		if err != nil {
			return nil, hcl.Diagnostics{failure("Cannot start a provider", err, source.Range.Ptr())}
		}
		return running, nil
	}
	sent.try(e)
	first := sent.told.CompareAndSwap(false, true)
	switch {
	case !sent.failed:
		// Its warnings are told once.
		if first {
			return sent.running, sent.diags
		}
		return sent.running, nil
	case first:
		return nil, sent.diags
	}
	return nil, hcl.Diagnostics{failure("Cannot use a provider", fmt.Errorf("the provider %q does not run on %s: its first error tells why", source.Name, sent.name()), source.RunOn.Range.Ptr())}
}

func (s *sentProvider) name() string { return s.source.RunOn.Host.Address() }

// start sends a provider to its machine, starts it there and configures it.
func (e *Engine) start(sent *sentProvider) (*provider.Provider, hcl.Diagnostics) {
	refused := func(err error) hcl.Diagnostics {
		return hcl.Diagnostics{failure("Cannot start a provider", fmt.Errorf("the provider %q does not run on %s: %w", sent.source.Name, sent.name(), err), sent.source.RunOn.Range.Ptr())}
	}
	// The one of this computer gives the schemas.
	here, err := e.Provider(sent.source)
	if err != nil {
		return nil, refused(err)
	}
	e.mutex.Lock()
	if e.closed {
		e.mutex.Unlock()
		return nil, refused(errInterrupted)
	}
	e.starting.Add(1)
	e.mutex.Unlock()
	defer e.starting.Done()

	program, err := e.senders.send(e.context, e.trust.expected(sent.host), sent.privileged, func(platform string) (string, error) { return e.programFor(sent, platform) })
	var running *provider.Provider
	if err == nil {
		running, err = provider.StartOn(e.context, program, here)
	}
	if err != nil {
		if e.context.Err() != nil {
			err = errInterrupted
		}
		sent.err = err
		return nil, refused(err)
	}
	e.mutex.Lock()
	closed := e.closed
	if !closed {
		e.running[sent.source.Name+" on a machine"] = running
	}
	e.mutex.Unlock()
	if closed {
		running.Close()
		return nil, refused(errInterrupted)
	}
	diags := running.Configure(e.context, sent.value)
	if diags.HasErrors() {
		diags = sent.explain(running, diags)
	}
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil {
			diagnostic.Subject = sent.source.RunOn.Range.Ptr()
		}
	}
	return running, diags
}

// programFor returns the program to send to a machine, once checked.
func (e *Engine) programFor(sent *sentProvider, text string) (string, error) {
	platform, err := registry.ParsePlatform(text)
	if err != nil {
		return "", err
	}
	source := sent.source
	var program string
	if source.Published == nil {
		program, err = ownProgram(source, platform)
	} else {
		e.mutex.Lock()
		program, err = e.installed.ProgramFor(*source.Published, source.Constraint, platform)
		e.mutex.Unlock()
	}
	if err == nil {
		err = provider.CheckProgram(program, platform.String())
	}
	if err != nil {
		return "", err
	}
	info, err := os.Stat(program)
	if err != nil {
		return "", err
	}
	_, _ = fmt.Fprintf(e.senders.say, "Sending the provider %q to %s: %s, %.1f MB.\n", source.Name, sent.name(), platform, float64(info.Size())/1e6)
	return program, nil
}

// ownProgram returns the program for a platform of a provider that is a file: it
// has the name of the platform at its end, unless it is the one of this computer.
func ownProgram(source *config.Source, platform registry.Platform) (string, error) {
	named := source.Declared + "_" + platform.String()
	if _, err := os.Stat(named); err == nil {
		return named, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if platform != registry.ThisPlatform {
		return "", fmt.Errorf("%s is for this computer, %s, and the machine is %s: put its program for the machine in %s", source.Declared, registry.ThisPlatform, platform, named)
	}
	return source.Program, nil
}

// explain adds to the errors of a provider why it ended, if it did: they only tell
// that its connection was closed.
func (s *sentProvider) explain(running *provider.Provider, diags hcl.Diagnostics) hcl.Diagnostics {
	if err := running.Failure(); err != nil {
		return append(slices.Clone(diags), failure(fmt.Sprintf("Failure of the provider %q on %s", s.source.Name, s.name()), err, nil))
	}
	return diags
}

// explain adds to the errors of a provider those of its tunnels and of its machine.
func (e *Engine) explain(name string, diags hcl.Diagnostics) hcl.Diagnostics {
	diags = e.tunnels.explain(name, diags)
	if sent := e.senders.of(name); diags.HasErrors() && sent != nil && sent.running != nil {
		return sent.explain(sent.running, diags)
	}
	return diags
}

// lost tells that a provider ended before the command, with its machine.
func (e *Engine) lost(name string) (host string, lost bool) {
	if sent := e.senders.of(name); sent != nil && sent.running != nil && sent.running.Failure() != nil {
		return sent.name(), true
	}
	return "", false
}

// machineOf returns where a provider runs as a text, for the sum of a plan. It is
// empty for this computer.
func (e *Engine) machineOf(name string) string {
	sent := e.senders.of(name)
	if sent == nil {
		return ""
	}
	text := fmt.Sprintf("%s@%s privileged=%t", sent.host.User, sent.host.Endpoint(), sent.privileged)
	if sent.host.Keys != "" {
		text += " host_key=" + sent.host.Keys
	}
	return text
}

// hostName returns the name of the host that has an object, empty when its provider
// runs on this computer.
func (o *object) hostName() string {
	on := o.source.RunOn
	switch {
	case on == nil:
		return ""
	case on.Host == nil:
		return laterValue
	}
	return on.Host.Name
}
