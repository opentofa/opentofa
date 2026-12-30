// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import "golang.org/x/sys/unix"

// The requests that read and change the settings of a terminal.
const (
	readSettings  = unix.TIOCGETA
	writeSettings = unix.TIOCSETA
)
