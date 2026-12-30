// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/version"
)

// Run executes the command line with the arguments that follow the name of
// the program and returns its exit code. It writes the logs that the environment
// asks for.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	stderr, stop, err := logging.Start(stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "tofa: %s\n", err)
		return exitCode(args, ExitUsage)
	}
	defer stop()
	start, command := time.Now(), ""
	if !disablesColor(args) {
		stdout, stderr = screenOf(stdout), screenOf(stderr)
	}
	given := parseGlobal(args, stderr)
	// The arguments may hold secrets.
	if given.command != nil {
		command = given.command.name
	}
	logging.Info("command started", "command", command, "version", version.Version, "platform", runtime.GOOS+"_"+runtime.GOARCH)
	code := exitCode(args, given.execute(stdin, stdout, stderr))
	logging.Info("command ended", "command", command, "code", code, logging.Since(start))
	return code
}

// exitCode returns the exit code of a command. With -detailed-exitcode, 2 only tells
// that there are changes: a CI must not take a mistake in the command line for them.
func exitCode(args []string, code int) int {
	switch {
	case code == changesFound:
		return ExitChanges
	case code == incomplete:
		return ExitError
	case code == ExitUsage && has(args, detailedOption.name):
		return ExitError
	}
	return code
}
