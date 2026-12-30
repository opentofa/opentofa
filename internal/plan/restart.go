// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// restartPause is the time between two attempts to reach a machine that restarts. The tests
// change it.
var restartPause = time.Second

var errInstalledOnly = errors.New("interrupted: the system is installed, and its machine was not restarted. The next apply does it")

// succeed makes a system, then has its machine run it. The state has the system, with its key,
// before the restart: whatever happens next, another apply goes on from there.
func (p *Plan) succeed(change *Change, kind resource.Successor, expected bool, done func(*Change)) error {
	at, key := &change.at, change.Desired.Attributes[kind.Key()]
	found, err := at.read(key, nil)
	if err != nil {
		return err
	}
	switch {
	case !expected && !found.Equal(change.Actual), found == nil && change.Actual != nil, found != nil && change.Actual == nil && change.deferred == nil:
		return changed(key)
	case found == nil:
		if _, err := at.write(change.Desired); err != nil {
			return err
		}
		at.machine.installed.Store(true)
		if found, err = at.read(key, nil); err != nil {
			return err
		}
	}
	if found == nil || len(kind.HostKeys(found.Attributes)) == 0 {
		return fmt.Errorf("%s is not there after its installation", key)
	}
	if !kind.Runs(found.Attributes) {
		if err := p.record(func() (bool, error) { return p.save(change, found) }); err != nil {
			return err
		}
		at.known = found.Attributes
		if p.engine != nil && p.engine.group.IsInterrupted() {
			return errInstalledOnly
		}
		if err := p.restart(change, kind, found); err != nil {
			return err
		}
		if found, err = at.read(key, nil); err != nil {
			return err
		}
	}
	if !found.Satisfies(change.Desired) {
		return fmt.Errorf("%s is not as declared after the restart%s", key, change.difference(found, change.Desired))
	}
	if err := p.record(func() (bool, error) { return p.save(change, found) }); err != nil {
		return err
	}
	at.machine.awaits.Store(nil)
	p.mutex.Lock()
	defer p.mutex.Unlock()
	done(change)
	return nil
}

// restart has a machine run the system that was found on it, and replaces the connection to
// this machine. From then on, only the keys of this system are accepted.
func (p *Plan) restart(change *Change, kind resource.Successor, found *resource.Object) error {
	at := change.at
	next := at.host
	next.Fresh, next.Keys = true, transport.JoinKeys(kind.HostKeys(found.Attributes))
	// The key that the machine shows now only serves to tell what comes back.
	early, err := p.machines.connect(next)
	var shown *transport.Refused
	switch {
	case err == nil:
		_ = early.Close()
		return errors.New("the machine already shows the key of the system that it does not run yet: it was not restarted")
	case !errors.As(err, &shown):
		return fmt.Errorf("the machine was not restarted: %w", err)
	}
	patience := kind.RestartTime(change.Desired.Options)
	p.say("%s: %s restarts to run it. Waiting for its key, %d seconds at most.\n", change.Address, change.Host, int(patience.Seconds()))
	logging.Info("restarting a machine", "machine", next.Name(), "host_key", next.Keys)
	_, err = at.do(agent.Request{Operation: agent.Restart, Key: change.Desired.Attributes[kind.Key()], Known: at.allKnown()})
	var gone *transport.Unreachable
	var stopped *agent.Stopped
	if err != nil && !errors.As(err, &gone) && !errors.As(err, &stopped) {
		return fmt.Errorf("the machine was not restarted: %w", err)
	}
	at.machine.leave()
	var interrupted <-chan struct{}
	if p.engine != nil {
		interrupted = p.engine.group.Interrupted()
	}
	machine, err := p.machines.await(next, shown.Key, patience, interrupted)
	if err != nil {
		return err
	}
	p.machines.trust.set(at.host, &succession{address: change.Address, host: change.Host, endpoint: at.host.Endpoint(), keys: kind.HostKeys(found.Attributes), former: strings.Fields(at.host.Keys), runs: true})
	at.machine.replace(machine)
	return nil
}

// say tells what takes a while.
func (p *Plan) say(format string, arguments ...any) {
	if p.engine != nil && p.engine.senders.say != nil {
		_, _ = fmt.Fprintf(p.engine.senders.say, format, arguments...)
	}
}

// leave ends the connection to a machine that restarts.
func (c *connection) leave() {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.lost = true
	_ = c.machine.Close()
}

// replace gives a connection the machine as it is reached now.
func (c *connection) replace(machine transport.Machine) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.lost, c.machine = false, machine
}

// await reaches a machine that restarts once it has the keys of its new system. Former is the
// key that it showed before.
func (m *machines) await(host transport.Host, former string, patience time.Duration, interrupted <-chan struct{}) (transport.Machine, error) {
	const again = "Then apply again: the installation is kept, and goes on from there"
	deadline, away := time.Now().Add(patience), false
	for {
		machine, err := m.connect(host)
		if err == nil {
			logging.Info("machine restarted", "machine", host.Name())
			return machine, nil
		}
		var refused *transport.Refused
		var unreachable *transport.Unreachable
		late := !time.Now().Before(deadline)
		switch {
		case errors.As(err, &refused) && refused.Key != former:
			return nil, fmt.Errorf("after the restart, the SSH server of %s shows the key %s (%s), and the system that was just installed has %s. Nothing was sent. "+
				"The machine may have started again from the medium that installs it, with a new key: it does so in a loop when its firmware starts this medium before the disk. "+
				"Remove the medium, or put the disk first, and restart the machine. If its console does not show this key, another machine answers at this address. %s",
				host.Address, refused.Key, refused.Type, host.Keys, again)
		case refused != nil && away:
			return nil, fmt.Errorf("after the restart, the SSH server of %s shows the same key as before, %s: the machine started again on the system that installs it, and not on the new one, whose key is %s. "+
				"Remove the medium, or put the disk first in the firmware, and restart the machine. %s", host.Address, former, host.Keys, again)
		case refused != nil && late:
			return nil, fmt.Errorf("the SSH server of %s still shows the same key as before, %s, after %d seconds: the machine did not restart. "+
				"Look at its console, and restart it without the medium that installs it. %s", host.Address, former, int(patience.Seconds()), again)
		case late:
			return nil, &transport.Unreachable{Lost: true, Err: fmt.Errorf("the machine does not answer as the new system after %d seconds: %w. "+
				"Look at its console: it may need more time, have another address, or not start from its disk. %s", int(patience.Seconds()), err, again)}
		}
		away = away || errors.As(err, &unreachable)
		select {
		case <-interrupted:
			return nil, errors.New("interrupted while the machine restarts: the installation is kept, and the next apply goes on from there once the machine answers")
		case <-time.After(restartPause):
		}
	}
}
