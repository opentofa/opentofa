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
		return ExitError
	}
	defer stop()
	start, command := time.Now(), ""
	colors, shown := !disablesColor(args), &view{eachError: true, stdout: raw(stdout)}
	stdout, stderr = screen{Writer: raw(stdout), colors: colors && hasColors(stdout), view: shown, said: &messages{}}, screen{Writer: raw(stderr), colors: colors && hasColors(stderr), view: shown, said: &messages{}, isError: true}
	given := parseGlobal(args, stderr)
	// The arguments may hold secrets.
	if given.command != nil {
		command = given.command.name
	}
	logging.Info("command started", "command", command, "version", version.Version, "platform", runtime.GOOS+"_"+runtime.GOARCH)
	if isTerminal(stdin) {
		viewOf(stderr).terminal = stdin
	}
	code := exitCode(given.execute(stdin, stdout, stderr))
	if err := shown.end(); err != nil && code == ExitOK {
		_, _ = fmt.Fprintf(raw(stderr), "tofa: %s\n", err)
		code = ExitError
	}
	logging.Info("command ended", "command", command, "code", code, logging.Since(start))
	return code
}

// exitCode returns the exit code of a command.
func exitCode(code int) int {
	switch code {
	case changesFound:
		return ExitChanges
	case incomplete:
		return ExitError
	}
	return code
}
