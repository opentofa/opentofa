// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	// ProviderReady is the line that tells that the program was received.
	ProviderReady = "tofa-provider ready"
	// MaxLine is the longest line of the start of a stream.
	MaxLine = 64 << 10
	// endDelay is how long a provider has to end by itself, once nothing can
	// reach it any more.
	endDelay = time.Second
)

// Launch is what a provider starts with.
type Launch struct {
	// Environment holds the variables to add to those of the machine, as NAME=VALUE.
	Environment []string `json:"environment"`
}

// Provide receives a provider of Terraform or OpenTofu, runs it and carries the
// connection to it. The directory is one that only the current user can read: the
// program and its socket are there, so that nobody else can reach the provider.
//
// The input holds the program, compressed with gzip, then a Launch on one line,
// then what goes to the socket. The output holds ProviderReady once the program is
// there, the line by which the provider tells where it listens, then what comes
// from the socket. The provider never outlives the input.
func Provide(directory string, in io.Reader, out io.Writer, messages *os.File) error {
	input := bufio.NewReader(in)
	program := filepath.Join(directory, "terraform-provider")
	if err := receive(input, program); err != nil {
		return fmt.Errorf("cannot receive the provider: %w", err)
	}
	if _, err := fmt.Fprintln(out, ProviderReady); err != nil {
		return err
	}
	text, err := ReadLine(input, MaxLine)
	if errors.Is(err, io.EOF) {
		return nil // It was not needed in the end.
	}
	var launch Launch
	if err == nil {
		err = json.Unmarshal([]byte(text), &launch)
	}
	if err != nil {
		return err
	}

	// Linux kills the provider when the thread that started it ends.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	command := exec.Command(program)
	// Its socket is where these variables tell.
	command.Env = append(append(os.Environ(), launch.Environment...), "PLUGIN_UNIX_SOCKET_DIR="+directory, "TMPDIR="+directory)
	command.Stderr, command.SysProcAttr = messages, ownGroup()
	stdout, theirs, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = stdout.Close() }()
	command.Stdout = theirs
	err = command.Start()
	_ = theirs.Close()
	if err != nil {
		return fmt.Errorf("cannot start the provider: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = command.Wait()
	}()
	defer func() {
		// With what it started.
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		<-exited
	}()

	// The end of the input is seen even when the provider reads nothing.
	left := make(chan struct{})
	toProvider, received := io.Pipe()
	go func() {
		defer close(left)
		_, err := io.Copy(received, input)
		_ = received.CloseWithError(err)
	}()
	defer func() { _ = toProvider.Close() }()

	first := make(chan string, 1)
	go func() {
		lines := bufio.NewReader(stdout)
		if line, err := ReadLine(lines, MaxLine); err == nil {
			first <- line
		}
		_, _ = io.Copy(io.Discard, lines)
	}()
	var line string
	select {
	case line = <-first:
	case <-exited:
		return fmt.Errorf("the provider stopped before it was ready: %s", command.ProcessState)
	case <-left:
		return nil
	}
	socket, err := dialProvider(line, directory)
	if err != nil {
		return err
	}
	defer func() { _ = socket.Close() }()
	if _, err := fmt.Fprintln(out, line); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(socket, toProvider)
		_ = socket.CloseWrite()
	}()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		_, _ = io.Copy(out, socket)
	}()

	select {
	case <-left:
		_ = socket.Close()
		within(exited, endDelay)
		return nil
	case <-exited:
		// What it had answered still goes.
		within(sent, endDelay)
	case <-sent:
		within(exited, endDelay)
	}
	select {
	case <-exited:
		if !command.ProcessState.Success() {
			return fmt.Errorf("the provider stopped: %s", command.ProcessState)
		}
	default:
	}
	return nil
}

func within(done <-chan struct{}, limit time.Duration) {
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// receive writes the program that a stream starts with, and leaves the rest of the
// stream.
func receive(from *bufio.Reader, path string) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	content, err := gzip.NewReader(from)
	if err != nil {
		return err
	}
	// What follows is not another part of the program.
	content.Multistream(false)
	_, err = io.Copy(file, content)
	return err
}

// dialProvider opens the connection that the first line of a provider tells about, as in
// 1|6|unix|/tmp/plugin123|grpc|CERTIFICATE. What others could reach is refused.
func dialProvider(line, directory string) (*net.UnixConn, error) {
	parts := strings.Split(line, "|")
	if len(parts) < 4 {
		return nil, fmt.Errorf("the program does not start as a provider does: %q", line[:min(len(line), 200)])
	}
	if parts[2] != "unix" || filepath.Dir(filepath.Clean(parts[3])) != filepath.Clean(directory) {
		return nil, fmt.Errorf("the provider listens on %q %q, and not on a socket of its own directory: it cannot run on a machine", parts[2], parts[3])
	}
	return net.DialUnix("unix", nil, &net.UnixAddr{Net: "unix", Name: parts[3]})
}

// ReadLine reads a line without its end, and refuses one that is too long.
func ReadLine(from *bufio.Reader, most int) (string, error) {
	var line []byte
	for {
		one, err := from.ReadByte()
		if err != nil {
			return "", err
		}
		if one == '\n' {
			return strings.TrimSuffix(string(line), "\r"), nil
		}
		if line = append(line, one); len(line) > most {
			return "", fmt.Errorf("a line has more than %d bytes", most)
		}
	}
}
