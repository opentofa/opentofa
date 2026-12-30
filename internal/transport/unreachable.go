// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
)

// Unreachable reports a machine that does not answer, or no longer does: it may be off.
// What a machine, or the configuration of SSH, refuses is another error.
type Unreachable struct {
	// Lost tells that the machine answered before.
	Lost bool
	// Err is what ssh wrote about it.
	Err error
}

func (u *Unreachable) Error() string { return u.Err.Error() }
func (u *Unreachable) Unwrap() error { return u.Err }

// silent is the error of a machine that did not write the first line of the script.
type silent struct{ error }

func (s silent) Unwrap() error { return s.error }

// noAnswer are the lines with which ssh tells that nothing answers at an address, or
// that a machine it goes through does not reach it. A name that means nothing is not
// there: it is more likely a mistake in the configuration than a machine that is off.
var noAnswer = regexp.MustCompile(`(?m)^(ssh: connect to host .*|channel \d+: open failed: connect failed): (No route to host|Connection timed out|Operation timed out|Connection refused|Network is unreachable|Host is down)\r?$|^Connection timed out during banner exchange\r?$`)

// lost tells that ssh lost its connection, or never had one. A signal that stops ssh
// stops its connection.
func lost(command *exec.Cmd) bool {
	if command.ProcessState == nil {
		return false
	}
	code := command.ProcessState.ExitCode()
	return code == lostCode || code < 0
}

// explained returns the error of a command of ssh that ended before what it was started
// for: it tells whether the machine can be reached, or was refused for its key.
func explained(command *exec.Cmd, host Host, err error) error {
	err = host.refusal(err)
	var refused *Refused
	var before silent
	switch isSilent := errors.As(err, &before); {
	case errors.As(err, &refused):
	case !lost(command):
	case !isSilent:
		return &Unreachable{Lost: true, Err: err}
	case noAnswer.MatchString(before.Error()):
		return &Unreachable{Err: err}
	}
	return err
}

// remote is the agent of a machine that ssh reaches.
type remote struct {
	*agent.Client
	host    Host
	command *exec.Cmd
}

// Do sends a request. When the connection ends instead of an answer, nobody knows whether
// it was done.
func (r *remote) Do(request agent.Request) (*resource.Object, error) {
	object, err := r.Client.Do(request)
	var stopped *agent.Stopped
	if !errors.As(err, &stopped) {
		return object, err
	}
	// Its exit code tells whether the agent stopped, or the connection.
	_ = r.Close()
	if !lost(r.command) {
		return nil, err
	}
	return nil, &Unreachable{Lost: true, Err: fmt.Errorf("the connection to %s is lost: %s", r.host.Address, strings.TrimSpace(stopped.Reason))}
}
