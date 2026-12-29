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

	"github.com/opentofa/opentofa/internal/agent"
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
		return deploy(exec.Command("ssh", c.arguments(host)...), c.agents())
	}
	server := &agent.Server{Root: "/"}
	if os.Geteuid() != 0 {
		server.Elevate = func() (*agent.Client, error) {
			return deploy(exec.Command("sh", "-c", script), c.agents())
		}
	}
	return server, nil
}

// arguments returns the arguments of ssh that run the script on a host.
func (c Connector) arguments(host Host) []string {
	return append(c.options(host), remoteCommand(host, script)...)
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
