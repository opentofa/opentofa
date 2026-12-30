// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Check is a condition that the machine meets. When it does not, the change is
// to wait for it.
type Check struct{}

// Key returns the attribute that identifies a check.
func (Check) Key() string { return "command" }

// Arguments returns the arguments of a check.
func (Check) Arguments() map[string]Argument {
	return map[string]Argument{
		"command": {Required: true, Check: func(value string) string {
			if value == "" {
				return "The command is empty."
			}
			return ""
		}},
		"timeout": {Option: true, Check: checkNumber},
	}
}

// Object returns the check that the arguments describe.
func (Check) Object(arguments map[string]string) *Object {
	return &Object{
		Attributes: map[string]string{"command": arguments["command"]},
		Options:    copySet(arguments, map[string]string{"timeout": "60"}, "timeout"),
	}
}

// Read returns the check when the machine meets it, nil otherwise.
func (Check) Read(root, command string) (*Object, error) {
	if err := succeeds(root, command); err != nil {
		return nil, notRun(err)
	}
	return &Object{Attributes: map[string]string{"command": command}}, nil
}

// Write waits for the command to succeed.
func (Check) Write(root string, object *Object) error {
	seconds, err := strconv.Atoi(object.Options["timeout"])
	if err != nil {
		return err
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		err := succeeds(root, object.Attributes["command"])
		if err == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("still not met after %d seconds: %w", seconds, err)
		}
		time.Sleep(min(time.Second, time.Until(deadline)))
	}
}

// Removable is always false: there is nothing to remove.
func (Check) Removable(bool) bool { return false }

// Delete is not possible.
func (Check) Delete(string, string) error { return errors.New("a check cannot be deleted") }
