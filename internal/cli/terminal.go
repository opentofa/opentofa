// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"
)

// isTerminal tells whether an input or an output is a terminal, which /dev/null is not.
func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

// withoutEcho reads something while a terminal does not show what is typed. The
// terminal shows it again afterwards, also when a signal ends the command.
func withoutEcho(terminal *os.File, read func() error) (err error) {
	file := int(terminal.Fd())
	settings, err := unix.IoctlGetTermios(file, readSettings)
	if err != nil {
		return err
	}
	restore := func() error { return unix.IoctlSetTermios(file, writeSettings, settings) }
	signals, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(signals, unix.SIGINT, unix.SIGTERM, unix.SIGHUP)
	defer signal.Stop(signals)
	defer close(done)
	go func() {
		select {
		case received := <-signals:
			_ = restore()
			// Nothing catches it any more: it ends the command.
			signal.Reset(received)
			_ = unix.Kill(os.Getpid(), received.(unix.Signal))
		case <-done:
		}
	}()
	quiet := *settings
	quiet.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(file, writeSettings, &quiet); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, restore()) }()
	return read()
}
