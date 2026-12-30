// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bufio"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/logging"
)

// agents holds the compressed agent of each platform, put there by make
// agents.
//
//go:embed all:agents
var embedded embed.FS

// platformMark starts the line that gives the platform of a machine.
const platformMark = "tofa-platform "

// script receives the agent on its input, in a directory that only the user
// can read, runs it, then deletes it, also when the connection is lost.
const script = `d=$(mktemp -d) || exit 1; ` +
	`clean() { rm -rf "$d"; }; trap clean EXIT; trap "exit 1" HUP INT TERM; ` +
	`echo "` + platformMark + `$(uname -sm)"; ` +
	`read -r size && [ -n "$size" ] || exit 1; ` +
	`head -c "$size" | gzip -dc >"$d/tofa-agent" && ` +
	`chmod 700 "$d/tofa-agent" && "$d/tofa-agent"`

// deploy starts a command that runs the script, and sends it the agent of
// its platform. The command has its own group: an interruption typed in the terminal
// would otherwise stop it before the change under way.
func deploy(command *exec.Cmd, agents fs.FS) (*agent.Client, error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	process, err := agent.Start(command)
	if err != nil {
		return nil, err
	}
	if _, err := sendAgent(process, agents); err != nil {
		return nil, err
	}
	return process.Client()
}

// sendAgent sends the agent to a process that runs the script, which it stops when
// that fails, and returns the platform of the machine.
func sendAgent(process *agent.Process, agents fs.FS) (string, error) {
	output := bufio.NewReader(process.Output)
	process.Output = output
	platform, err := readPlatform(output)
	if err != nil {
		return "", silent{process.Fail(fmt.Errorf("the machine did not answer: %w", err))}
	}
	program, err := fs.ReadFile(agents, "agents/tofa-agent_"+platform+".gz")
	if err != nil {
		_ = process.Fail(err)
		return "", fmt.Errorf("this build of tofa has no agent for %s", platform)
	}
	logging.Trace("sending the agent", "platform", platform, "bytes", len(program))
	if _, err = fmt.Fprintf(process.Input, "%d\n", len(program)); err == nil {
		_, err = process.Input.Write(program)
	}
	if err != nil {
		return "", process.Fail(fmt.Errorf("cannot send the agent: %w", err))
	}
	return platform, nil
}

// readPlatform reads the platform of a machine, after what its shell may
// write when it starts.
func readPlatform(output *bufio.Reader) (string, error) {
	for {
		// Neither its text nor its memory is trusted.
		line, err := agent.ReadLine(output, agent.MaxLine)
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), platformMark); ok {
			return platform(name), nil
		}
		if errors.Is(err, io.EOF) {
			return "", io.ErrUnexpectedEOF
		} else if err != nil {
			return "", err
		}
	}
}

// platform turns the output of uname -sm into the name Go gives to it.
func platform(uname string) string {
	system, machine, _ := strings.Cut(strings.ToLower(uname), " ")
	switch machine {
	case "x86_64":
		machine = "amd64"
	case "aarch64":
		machine = "arm64"
	}
	return system + "_" + machine
}
