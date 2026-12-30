// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"maps"
	"slices"
)

// Action is a type of operation. It has no state: it is done or not.
type Action interface {
	Arguments() map[string]Argument
	// Run does the operation on the running system.
	Run(arguments map[string]string) error
}

var actions = map[string]Action{
	"command":         Command{},
	HealthCheckType:   HealthCheck{},
	"service_reload":  serviceAction{"reload"},
	"service_restart": serviceAction{"restart"},
}

// LookupAction returns a type of action by name.
func LookupAction(name string) (Action, bool) {
	a, ok := actions[name]
	return a, ok
}

// ActionTypes returns the names of the types of actions, sorted.
func ActionTypes() []string { return slices.Sorted(maps.Keys(actions)) }

// Command runs a command in a shell.
type Command struct{}

// Arguments returns the arguments of a command.
func (Command) Arguments() map[string]Argument {
	return map[string]Argument{"command": {Required: true, Check: func(value string) string {
		if value == "" {
			return "The command is empty."
		}
		return ""
	}}}
}

// Run runs the command.
func (Command) Run(arguments map[string]string) error {
	if arguments["command"] == "" {
		return errors.New("there is no command")
	}
	_, err := output("/", "sh", "-c", arguments["command"])
	return err
}

// serviceAction runs a verb of systemctl on a service.
type serviceAction struct{ verb string }

func (serviceAction) Arguments() map[string]Argument {
	return map[string]Argument{"name": Service{}.Arguments()["name"]}
}

func (a serviceAction) Run(arguments map[string]string) error {
	if _, err := output("/", "systemctl", "daemon-reload"); err != nil {
		return err
	}
	_, err := output("/", "systemctl", a.verb, "--", arguments["name"])
	return err
}
