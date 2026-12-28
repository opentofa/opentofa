// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// Connect returns the machine of a host.
type Connect func(transport.Host) (transport.Machine, error)

// machines holds a connection to each machine that was needed.
type machines struct {
	connect Connect
	open    map[string]transport.Machine
}

func (m *machines) get(host transport.Host) (transport.Machine, error) {
	if machine, ok := m.open[host.Endpoint()]; ok {
		return machine, nil
	}
	machine, err := m.connect(host)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", host.Address, err)
	}
	m.open[host.Endpoint()] = machine
	return machine, nil
}

func (m *machines) close() error {
	var errs []error
	for _, machine := range m.open {
		errs = append(errs, machine.Close())
	}
	clear(m.open)
	return errors.Join(errs...)
}

// place is where the objects of a type are read and written.
type place struct {
	host       transport.Host
	machine    transport.Machine
	typeName   string
	privileged bool
}

func (p place) read(key string) (*resource.Object, error) {
	return p.do(agent.Request{Operation: agent.Read, Key: key})
}

func (p place) write(object *resource.Object) error {
	_, err := p.do(agent.Request{Operation: agent.Write, Object: object})
	return err
}

func (p place) remove(key string) error {
	_, err := p.do(agent.Request{Operation: agent.Delete, Key: key})
	return err
}

func (p place) do(request agent.Request) (*resource.Object, error) {
	request.Type = p.typeName
	request.Privileged = p.privileged
	object, err := p.machine.Do(request)
	if err != nil && !p.privileged && strings.Contains(err.Error(), "permission denied") {
		return nil, fmt.Errorf("%w (privileged = true manages it as root)", err)
	}
	return object, err
}

// reach tells how to reach a declared host. It is false when a value is not
// known.
func reach(declared *config.Host) (transport.Host, bool) {
	connection := declared.Value.GetAttr("connection")
	if !connection.IsKnown() || connection.Type() != cty.String {
		return transport.Host{}, false
	}
	if connection.AsString() == config.ConnectionLocal {
		return transport.Host{Local: true}, true
	}
	address, user, port := declared.Value.GetAttr("address"), declared.Value.GetAttr("user"), declared.Value.GetAttr("port")
	if !address.IsKnown() || !user.IsKnown() || !port.IsKnown() || address.IsNull() {
		return transport.Host{}, false
	}
	host := transport.Host{Address: address.AsString()}
	if !user.IsNull() {
		host.User = user.AsString()
	}
	if !port.IsNull() {
		number, _ := port.AsBigFloat().Int64()
		host.Port = int(number)
	}
	return host, true
}

// lastPlace returns where a resource of the state is. The declaration of its
// host comes first, as the address of a machine can change; a host that is no
// longer declared is reached as it was.
func (p *Plan) lastPlace(configuration *config.Config, recorded *state.Resource) (place, error) {
	local := recorded.Connection == config.ConnectionLocal
	host := transport.Host{Local: local, Address: recorded.Address, User: recorded.User, Port: recorded.Port}
	if declared, ok := configuration.Hosts[recorded.Host]; ok {
		if current, known := reach(declared); known && current.Local == local {
			host = current
		}
	}
	machine, err := p.machines.get(host)
	return place{host: host, machine: machine, typeName: recorded.Type, privileged: recorded.Privileged}, err
}
