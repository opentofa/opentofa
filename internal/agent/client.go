// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/version"
)

// closeTimeout is how long an agent has to stop once its input is closed.
const closeTimeout = 10 * time.Second

// Client sends requests to an agent that another process holds.
type Client struct {
	command   *exec.Cmd
	input     io.WriteCloser
	requests  *json.Encoder
	responses *json.Decoder
	errors    *tail
	// closing waits for the end of the process once.
	closing func() error
}

// Stopped reports an agent that ended instead of answering.
type Stopped struct {
	// Reason is what its process wrote, or how it ended.
	Reason string
}

func (s *Stopped) Error() string { return "the agent stopped: " + s.Reason }

// Process is a started command whose input and output reach an agent.
type Process struct {
	Command *exec.Cmd
	Input   io.WriteCloser
	Output  io.Reader
	errors  *tail
}

// Start starts a command and connects to its input and its output.
func Start(command *exec.Cmd) (*Process, error) {
	process := &Process{Command: command, errors: &tail{}}
	command.Stderr = process.errors
	command.WaitDelay = closeTimeout
	var err error
	if process.Input, err = command.StdinPipe(); err != nil {
		return nil, err
	}
	if process.Output, err = command.StdoutPipe(); err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	return process, nil
}

// Fail stops the process and returns the error with what the process wrote
// about it.
func (p *Process) Fail(err error) error {
	_ = p.Input.Close()
	timer := time.AfterFunc(closeTimeout, func() { _ = p.Command.Process.Kill() })
	defer timer.Stop()
	_, _ = io.Copy(io.Discard, p.Output)
	_ = p.Command.Wait()
	if text := p.errors.String(); text != "" {
		return errors.New(text)
	}
	return err
}

// Log has what the process writes about its errors written elsewhere too, from now
// on.
func (p *Process) Log(to io.Writer) {
	p.errors.mutex.Lock()
	defer p.errors.mutex.Unlock()
	p.errors.also = to
}

// Messages returns the end of what the process wrote about its errors.
func (p *Process) Messages() string { return p.errors.String() }

// Client waits for the first message of the agent and returns its client.
func (p *Process) Client() (*Client, error) {
	client := &Client{
		command:   p.Command,
		input:     p.Input,
		requests:  json.NewEncoder(p.Input),
		responses: json.NewDecoder(p.Output),
		errors:    p.errors,
	}
	client.closing = sync.OnceValue(client.stop)
	var first hello
	if err := client.responses.Decode(&first); err != nil {
		return nil, p.Fail(fmt.Errorf("the agent did not start: %w", err))
	}
	if first.Version != version.Version {
		return nil, p.Fail(fmt.Errorf("the agent has the version %s instead of %s", first.Version, version.Version))
	}
	return client, nil
}

// Do sends a request and waits for its result.
func (c *Client) Do(request Request) (*resource.Object, error) {
	var response Response
	err := c.requests.Encode(request)
	if err == nil {
		err = c.responses.Decode(&response)
	}
	if err != nil {
		return nil, &Stopped{Reason: cmp.Or(c.errors.String(), err.Error())}
	}
	if response.Unanswered != "" {
		return nil, &resource.Unanswered{Reason: response.Unanswered}
	}
	if response.Error != "" {
		return nil, errors.New(response.Error)
	}
	return response.Object, nil
}

// Close stops the agent and waits for its end.
func (c *Client) Close() error { return c.closing() }

func (c *Client) stop() error {
	_ = c.input.Close()
	timer := time.AfterFunc(closeTimeout, func() { _ = c.command.Process.Kill() })
	defer timer.Stop()
	return c.command.Wait()
}

// tail keeps the end of what a process writes about its errors.
type tail struct {
	mutex sync.Mutex
	text  []byte
	// cut tells that the start is missing.
	cut bool
	// also gets all of it, nil for nothing.
	also io.Writer
}

const tailSize = 16 << 10

func (t *tail) Write(text []byte) (int, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.also != nil {
		_, _ = t.also.Write(text)
	}
	t.text = append(t.text, text...)
	if len(t.text) > tailSize {
		t.text, t.cut = bytes.Clone(t.text[len(t.text)-tailSize:]), true
	}
	return len(text), nil
}

func (t *tail) String() string {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	text := string(t.text)
	// A line without its start tells nothing, unless there is no other one.
	if _, rest, ok := strings.Cut(text, "\n"); ok && t.cut && strings.TrimSpace(rest) != "" {
		text = rest
	}
	return strings.TrimSpace(text)
}
