// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package transport reaches the machines: it copies the agent there, talks
// to it and leaves nothing behind.
package transport

import (
	"io/fs"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/resource"
)

// Host tells how to reach a machine.
type Host struct {
	// Local tells that it is the machine this process runs on.
	Local   bool
	Address string
	// User and Port are left to the configuration of SSH when they are not
	// set.
	User string
	Port int
	// Keys holds the fingerprints of the keys that the machine may have, separated by
	// spaces. When it is empty, the configuration of SSH tells which ones are known.
	Keys string
	// Fresh asks for a connection that does not go through one that is already
	// open: it tells whether the machine can still be reached.
	Fresh bool
}

// Endpoint identifies the machine: two hosts that have the same one are the
// same machine.
func (h Host) Endpoint() string {
	if h.Local {
		return "local"
	}
	return net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
}

// Name returns the endpoint as the logs show it: without a port, the configuration of
// SSH gives it.
func (h Host) Name() string { return strings.TrimSuffix(h.Endpoint(), ":0") }

// Machine runs requests on a machine.
type Machine interface {
	Do(request agent.Request) (*resource.Object, error)
	// Close removes the agent from the machine.
	Close() error
}

// Connector connects to machines.
type Connector struct {
	// SSHConfig is the configuration file given to ssh, its default ones
	// when it is empty.
	SSHConfig string
	// Agents holds the agents to send, those of this program when it is nil.
	Agents fs.FS
}

func (c Connector) agents() fs.FS {
	if c.Agents != nil {
		return c.Agents
	}
	return embedded
}

// Connect returns the machine of a host.
func (c Connector) Connect(host Host) (Machine, error) {
	if !host.Local {
		start := time.Now()
		logging.Debug("connecting to a machine", "machine", host.Name(), "command", c.shown(host))
		arguments, err := c.checked(host, c.arguments(host))
		if err != nil {
			return nil, err
		}
		command := exec.Command("ssh", arguments...)
		client, err := deploy(command, c.agents())
		if err != nil {
			logging.Debug("connection failed", "machine", host.Name(), logging.Failure(err), logging.Since(start))
			return nil, explained(command, host, err)
		}
		logging.Info("machine reached", "machine", host.Name(), logging.Since(start))
		return &remote{Client: client, host: host, command: command}, nil
	}
	server := &agent.Server{Root: "/"}
	if os.Geteuid() != 0 {
		server.Elevate = func() (*agent.Client, error) {
			logging.Debug("starting an agent", "machine", host.Name())
			return deploy(exec.Command("sh", "-c", script), c.agents())
		}
	}
	return server, nil
}

// arguments returns the arguments of ssh that run the script on a host.
func (c Connector) arguments(host Host) []string {
	return append(c.options(host), remoteCommand(host, script)...)
}

// shown returns the command that reaches a host, for the logs. It leaves out the
// script.
func (c Connector) shown(host Host) string {
	return strings.Join(append(append([]string{"ssh"}, c.options(host)...), "--", host.Address), " ")
}

// remoteCommand returns the last arguments of ssh. The login shell may not be a
// POSIX one; the text has no single quote.
func remoteCommand(host Host, text string) []string {
	return []string{"--", host.Address, "exec sh -c '" + text + "'"}
}

// options returns the options of ssh for a host. It never asks anything, so that
// a host whose key is not known is refused.
func (c Connector) options(host Host) []string {
	arguments := []string{
		"-T", "-a", "-x",
		"-o", "BatchMode=yes",
		"-o", "LogLevel=ERROR",
		"-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15",
		"-o", "ClearAllForwardings=yes",
	}
	if c.SSHConfig != "" {
		arguments = append(arguments, "-F", c.SSHConfig)
	}
	if host.Fresh {
		arguments = append(arguments, "-o", "ControlPath=none")
	}
	if host.User != "" {
		arguments = append(arguments, "-l", host.User)
	}
	if host.Port != 0 {
		arguments = append(arguments, "-p", strconv.Itoa(host.Port))
	}
	return arguments
}
