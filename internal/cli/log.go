// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"runtime"
	"strings"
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
		return ExitUsage
	}
	defer stop()
	start, command := time.Now(), ""
	// The other arguments may hold secrets.
	named := args
	if len(named) > 0 && strings.HasPrefix(named[0], "-chdir=") {
		named = named[1:]
	}
	if len(named) > 0 && !strings.HasPrefix(named[0], "-") {
		command = named[0]
	}
	logging.Info("command started", "command", command, "version", version.Version, "platform", runtime.GOOS+"_"+runtime.GOARCH)
	code := execute(args, stdin, stdout, stderr)
	logging.Info("command ended", "command", command, "code", code, logging.Since(start))
	return code
}
