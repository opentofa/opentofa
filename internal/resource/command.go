// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// output runs a command under a root directory and returns what it writes,
// also when it fails. The command cannot ask anything.
func output(root, name string, arguments ...string) (string, error) {
	return outputContext(context.Background(), root, name, arguments...)
}

// outputContext runs a command until a context ends.
func outputContext(ctx context.Context, root, name string, arguments ...string) (string, error) {
	return outputOf(ctx, nil, root, name, arguments...)
}

// outputFrom runs a command that reads an input.
func outputFrom(input io.Reader, root, name string, arguments ...string) (string, error) {
	return outputOf(context.Background(), input, root, name, arguments...)
}

func outputOf(ctx context.Context, input io.Reader, root, name string, arguments ...string) (string, error) {
	if root != "/" {
		arguments = append([]string{root, name}, arguments...)
		name = "chroot"
	}
	command := exec.CommandContext(ctx, name, arguments...)
	command.Stdin = input
	return outputOfCommand(command)
}

// outputOfCommand runs a command and returns its output. An error has what the
// command wrote about it.
func outputOfCommand(command *exec.Cmd) (string, error) {
	name := command.Args[0]
	command.WaitDelay = time.Second
	command.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if text := strings.TrimSpace(stderr.String()); err != nil && text != "" {
		return string(out), fmt.Errorf("%s: %w: %s", name, err, text)
	}
	if err != nil && !errors.Is(err, exec.ErrNotFound) {
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), err
}
