// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"slices"
	"sync"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/transport"
)

// tunnels holds the tunnels of a command, each one opened once: its address is the
// same one until the end.
type tunnels struct {
	mutex sync.Mutex
	open  func(transport.Host, string, func(transport.Host) transport.Host) (*transport.Tunnel, error)
	// opened holds the tunnels by where they lead, and named the same ones by
	// name.
	opened map[tunnelPlace]*transport.Tunnel
	named  map[string]*transport.Tunnel
	// through holds the machines of the tunnels by name.
	through map[string]transport.Host
	// unreached holds the names of the hosts that are only reached during the apply, by tunnel.
	unreached map[string]string
	// left holds the names of the hosts that a choice leaves out, by tunnel.
	left map[string]string
	// used holds the names of the tunnels that each provider uses.
	used   map[string][]string
	closed bool
}

type tunnelPlace struct {
	host   transport.Host
	target string
}

// OpenTunnels has the engine open the tunnels of the providers with a function.
// Without it, their addresses are not known.
func (e *Engine) OpenTunnels(open func(host transport.Host, target string, expect func(transport.Host) transport.Host) (*transport.Tunnel, error)) {
	e.tunnels.open, e.tunnels.opened = open, map[tunnelPlace]*transport.Tunnel{}
	e.tunnels.named, e.tunnels.used, e.tunnels.through = map[string]*transport.Tunnel{}, map[string][]string{}, map[string]transport.Host{}
	e.tunnels.left, e.tunnels.unreached = map[string]string{}, map[string]string{}
}

// Tunnel returns the address of this computer that leads to a target. This
// computer needs no tunnel to reach its own ones.
func (e *Engine) Tunnel(tunnel *config.Tunnel, through *config.Host, target string) (string, bool, error) {
	host, known := reach(through)
	e.tunnels.mutex.Lock()
	defer e.tunnels.mutex.Unlock()
	if e.tunnels.open != nil && !known {
		e.tunnels.unreached[tunnel.Name] = through.Name
	}
	if e.tunnels.open == nil || !known {
		return "", false, nil
	}
	delete(e.tunnels.unreached, tunnel.Name)
	if e.tunnels.closed {
		return "", false, errInterrupted
	}
	if host.Local {
		return target, true, nil
	}
	e.trust.meet(through.Name, host)
	place := tunnelPlace{host: host, target: target}
	opened, ok := e.tunnels.opened[place]
	if !ok {
		var err error
		if opened, err = e.tunnels.open(host, target, e.trust.expected); err != nil {
			return "", false, err
		}
		e.tunnels.opened[place] = opened
	}
	if delete(e.tunnels.left, tunnel.Name); !e.picks(through) {
		e.tunnels.left[tunnel.Name] = through.Name
	}
	e.tunnels.named[tunnel.Name], e.tunnels.through[tunnel.Name] = opened, host
	return opened.Address(), true, nil
}

// of returns the tunnels that a provider uses, by name.
func (t *tunnels) of(provider string) map[string]*transport.Tunnel {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	list := map[string]*transport.Tunnel{}
	for _, name := range t.used[provider] {
		if opened := t.named[name]; opened != nil {
			list[name] = opened
		}
	}
	return list
}

// use tells which tunnels the configuration of a provider uses.
func (t *tunnels) use(source *config.Source) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.used != nil {
		t.used[source.Name] = source.Tunnels
	}
}

// explain adds to the errors of a provider those of its tunnels: it only knows
// that its connection was closed.
func (t *tunnels) explain(name string, diags hcl.Diagnostics) hcl.Diagnostics {
	if !diags.HasErrors() {
		return diags
	}
	t.mutex.Lock()
	defer t.mutex.Unlock()
	diags = slices.Clone(diags)
	for _, tunnel := range t.used[name] {
		if opened := t.named[tunnel]; opened != nil {
			if err := opened.Err(); err != nil {
				diags = append(diags, failure("Failure of tunnel."+tunnel, err, nil))
			}
		}
	}
	return diags
}

// close closes the tunnels. No other one can be opened.
func (t *tunnels) close() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.closed = true
	var list []*transport.Tunnel
	for _, one := range t.opened {
		list = append(list, one)
	}
	each(len(list), func(i int) { list[i].Close() })
	clear(t.opened)
	clear(t.named)
}
