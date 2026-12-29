// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// TestAgentLeavesNothing starts the agent as sudo does. The user who sent it cannot
// delete what root leaves: the agent does it alone.
func TestAgentLeavesNothing(t *testing.T) {
	directory := t.TempDir()
	program := filepath.Join(directory, "tofa-agent")
	compressed, err := transporttest.Agents(t).Open("agents/tofa-agent_" + thisPlatform + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, content, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, end := range map[string]func(*exec.Cmd, io.Closer) error{
		"signal":     func(command *exec.Cmd, _ io.Closer) error { return command.Process.Signal(syscall.SIGTERM) },
		"connection": func(_ *exec.Cmd, input io.Closer) error { return input.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			command := exec.Command(program, "--provider")
			input, err := command.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			sent := gzip.NewWriter(input)
			if _, err := io.WriteString(sent, "#!/bin/sh\n"); err != nil {
				t.Fatal(err)
			}
			if err := sent.Close(); err != nil {
				t.Fatal(err)
			}
			if line, err := agent.ReadLine(bufio.NewReader(output), agent.MaxLine); err != nil || line != agent.ProviderReady {
				t.Fatalf("got %q and %v", line, err)
			}
			if left, err := filepath.Glob(filepath.Join(directory, "provider-*", "*")); err != nil || len(left) != 1 {
				t.Errorf("got %v and %v, want the program", left, err)
			}
			if err := end(command, input); err != nil {
				t.Fatal(err)
			}
			_ = command.Wait()
			if left, err := filepath.Glob(filepath.Join(directory, "provider-*")); err != nil || len(left) > 0 {
				t.Errorf("got %v and %v, want nothing left", left, err)
			}
		})
	}
}
