// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// HealthCheckType is the name of the type of the actions that tell whether a machine is
// well once it is changed.
const HealthCheckType = "health_check"

// HealthCheck runs a command that succeeds when the machine is well. Whoever asks for it
// tries again.
type HealthCheck struct{}

// Arguments returns the arguments of a health check.
func (HealthCheck) Arguments() map[string]Argument {
	return map[string]Argument{
		"command": Command{}.Arguments()["command"],
		"tries":   {Check: checkPositive},
		"delay":   {Check: checkPositive},
		"timeout": {Check: checkPositive},
	}
}

func checkPositive(value string) string {
	if number, err := strconv.ParseUint(value, 10, 31); err != nil || number == 0 {
		return "The value is a whole number, 1 or more."
	}
	return ""
}

// Run tries once. The timeout is then the one of this try.
func (h HealthCheck) Run(arguments map[string]string) error {
	limit := h.Tries(arguments).Limit
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	_, err := outputContext(ctx, "/", "sh", "-c", arguments["command"])
	if ctx.Err() != nil {
		return fmt.Errorf("the command was stopped after %s", limit)
	}
	return err
}

// Tries tells how many times a health check is tried.
type Tries struct {
	// Count is the largest number of tries, 0 for as many as the time allows.
	Count int
	// Delay is the time between two tries, and Limit the one for all of them.
	Delay, Limit time.Duration
}

// Tries returns the tries that the arguments of a health check ask for.
func (HealthCheck) Tries(arguments map[string]string) Tries {
	number := func(name string, usual int) int {
		if value, err := strconv.Atoi(arguments[name]); err == nil {
			return value
		}
		return usual
	}
	return Tries{Count: number("tries", 0), Delay: time.Duration(number("delay", 1)) * time.Second, Limit: time.Duration(number("timeout", 60)) * time.Second}
}
