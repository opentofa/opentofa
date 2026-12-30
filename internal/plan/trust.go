// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// trust knows the keys of the machines whose system was made by tofa: they are those that the
// state has of this system, which were read over a connection that was checked.
type trust struct {
	mutex sync.Mutex
	// recorded are the systems of the state, and machines the same ones by endpoint.
	recorded []*succession
	machines map[string]*succession
}

// succession is what the state has of the system of a machine.
type succession struct {
	address string
	// host is the name of the host, and endpoint its last one.
	host, endpoint string
	keys           []string
	// former are the keys that the host was declared with when another system made this one.
	// They no longer count once the machine runs the new system, which runs tells.
	former []string
	runs   bool
}

// successionOf returns what a resource of the state tells of the system of its machine, nil when
// it is not one.
func successionOf(address string, recorded *state.Resource) *succession {
	kind, _ := resource.Lookup(recorded.Type)
	successor, ok := kind.(resource.Successor)
	if !ok || recorded.Connection == config.ConnectionLocal {
		return nil
	}
	keys := successor.HostKeys(recorded.Attributes)
	if len(keys) == 0 {
		return nil
	}
	last := transport.Host{Address: recorded.Address, Port: recorded.Port}
	return &succession{address: address, host: recorded.Host, endpoint: last.Endpoint(), keys: keys, former: recorded.FormerKeys, runs: successor.Runs(recorded.Attributes)}
}

// remember takes the systems of a state, before the hosts are known.
func (t *trust) remember(saved *state.State) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.recorded, t.machines = nil, map[string]*succession{}
	for _, address := range saved.Addresses() {
		if recorded := saved.Resources[address]; recorded != nil {
			if one := successionOf(address, recorded); one != nil {
				t.recorded = append(t.recorded, one)
			}
		}
	}
}

// meet finds the system of a declared host that is about to be reached.
func (t *trust) meet(name string, host transport.Host) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if host.Local || t.machines[host.Endpoint()] != nil {
		return
	}
	for _, one := range t.recorded {
		if one.host == name || one.endpoint == host.Endpoint() {
			t.machines[host.Endpoint()] = one
			return
		}
	}
}

// learn finds the systems of all the hosts of a configuration and of a state.
func (t *trust) learn(configuration *config.Config, saved *state.State) {
	t.remember(saved)
	for name, declared := range configuration.Hosts {
		if host, known := reach(declared); known {
			t.meet(name, host)
		}
	}
	for _, one := range t.recorded {
		last := lastHost(configuration, saved.Resources[one.address])
		t.meet(one.host, last)
	}
}

// set tells which system a machine runs from now on.
func (t *trust) set(host transport.Host, now *succession) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.machines[host.Endpoint()] = now
}

func (t *trust) of(host transport.Host) *succession {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.machines[host.Endpoint()]
}

// hosts returns the same host with the keys that its machine may have, for one attempt after the
// other. Once the new system runs, those of the former one no longer count: another key that is
// declared replaces the one of the state. Until then, either system may answer.
func (s *succession) hosts(host transport.Host) []transport.Host {
	with := func(keys []string) transport.Host {
		keys = slices.Clone(keys)
		slices.Sort(keys)
		one := host
		one.Keys = transport.JoinKeys(slices.Compact(keys))
		return one
	}
	declared := strings.Fields(host.Keys)
	switch {
	case s.runs:
		declared = slices.DeleteFunc(declared, func(key string) bool { return slices.Contains(s.former, key) })
		if len(declared) == 0 {
			declared = s.keys
		}
		return []transport.Host{with(declared)}
	case len(declared) == 0:
		// The configuration of ssh knows the former one.
		return []transport.Host{with(s.keys), host}
	}
	return []transport.Host{with(slices.Concat(declared, s.keys))}
}

// expected returns a host with the keys to expect from its machine.
func (t *trust) expected(host transport.Host) transport.Host {
	if s := t.of(host); s != nil {
		return s.hosts(host)[0]
	}
	return host
}

// explain tells what another key means on a machine whose system is known.
func (s *succession) explain(err error, host transport.Host) error {
	var refused *transport.Refused
	if !errors.As(err, &refused) {
		return err
	}
	expected := strings.Join(strings.Fields(host.Keys), " or ")
	text := fmt.Sprintf("its SSH server shows the key %s (%s), and the system of %s has %s. Nothing was sent. ", refused.Key, refused.Type, s.address, expected)
	if s.runs {
		text += "If the machine was started again from the medium that installs it, remove this medium and restart it: nothing is installed again by itself. " +
			"If the key of this system was changed, put the new fingerprint in host_key. " +
			"To install it again, put there the fingerprint that the console shows, then use tofa state rm"
	} else {
		text = fmt.Sprintf("its SSH server shows the key %s (%s), and either %s was expected. Nothing was sent. ", refused.Key, refused.Type, expected) +
			"The machine was to restart to run " + s.address + ": it may have started again from the medium that installs it, with a new key. " +
			"Remove this medium and restart the machine, then apply again: the installation is kept. To go on without this, put in host_key the fingerprint that the console shows"
	}
	return &transport.Refused{Reason: text + ". Otherwise, another machine may answer at this address", Key: refused.Key, Type: refused.Type}
}

// dial opens a new connection to a machine, which has one of the keys that are expected.
func (m *machines) dial(host transport.Host) (transport.Machine, error) {
	system := m.trust.of(host)
	if system == nil {
		return m.connect(host)
	}
	var err error
	for _, one := range system.hosts(host) {
		var machine transport.Machine
		if machine, err = m.connect(one); err == nil {
			return machine, nil
		}
		var refused *transport.Refused
		if err = system.explain(err, one); !errors.As(err, &refused) {
			break
		}
	}
	return nil, err
}
