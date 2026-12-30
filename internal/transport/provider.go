// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/logging"
)

const (
	// providerScript runs the agent as the one that runs a provider, and
	// privilegedScript has it do so as root.
	providerScript   = script + " --provider"
	privilegedScript = providerScript + " --privileged"

	// lostCode is the exit code of ssh when its connection fails.
	lostCode = 255
	// maxExcerpt is how many lines are shown of what a provider wrote.
	maxExcerpt = 20
)

// Provider is the program of a provider that was sent to a machine. It runs there
// once it is launched, until it is stopped, and nothing is left of it then. What it
// answers, and its messages, are those of the machine: they are not trusted.
type Provider struct {
	host    Host
	process *agent.Process
	output  *bufio.Reader
	// answered tells that the machine did: it now has something to delete.
	answered atomic.Bool
	// near is the connection to the provider, once it is launched. ended is closed
	// after its end, whose reason is then known.
	near    net.Conn
	ended   chan struct{}
	failure error
}

// Send sends a provider to the machine of a host, as root when it is privileged.
// The function gives the path of the program for a platform, such as linux_amd64.
// What is sent must be stopped. The end of the context stops it too.
func (c Connector) Send(ctx context.Context, host Host, privileged bool, program func(platform string) (string, error)) (*Provider, error) {
	text := providerScript
	if privileged {
		text = privilegedScript
	}
	command := exec.CommandContext(ctx, "sh", "-c", text)
	if !host.Local {
		arguments, err := c.checked(host, append(c.options(host), remoteCommand(host, text)...))
		if err != nil {
			return nil, fmt.Errorf("cannot reach %s: %w", host.Address, err)
		}
		command = exec.CommandContext(ctx, "ssh", arguments...)
	}
	start := time.Now()
	logging.Debug("connecting to a machine for a provider", "machine", host.Name(), "privileged", privileged)
	p := &Provider{host: host}
	// An interruption typed in the terminal would otherwise stop ssh before the
	// change under way ends.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if p.answered.Load() {
			return p.process.Input.Close()
		}
		return syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
	}
	var err error
	if p.process, err = agent.Start(command); err != nil {
		return nil, err
	}
	platform, err := sendAgent(p.process, c.agents())
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", p.name(), p.explained(err))
	}
	p.output = p.process.Output.(*bufio.Reader)
	p.answered.Store(true)
	path, err := program(platform)
	var file *os.File
	if err == nil {
		file, err = os.Open(path)
	}
	if err != nil {
		_ = p.process.Fail(err)
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if err = compress(file, p.process.Input); err == nil {
		var line string
		if line, err = agent.ReadLine(p.output, agent.MaxLine); err == nil && line != agent.ProviderReady {
			err = fmt.Errorf("the machine answered %q", line[:min(len(line), 200)])
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot send the provider to %s: %w", p.name(), p.explained(p.process.Fail(err)))
	}
	if ctx.Err() != nil {
		// It may only see it later.
		p.Stop()
		return nil, ctx.Err()
	}
	logging.Info("provider sent", "machine", host.Name(), "program", path, "platform", platform, logging.Since(start))
	return p, nil
}

// Machine names the machine, for the logs.
func (p *Provider) Machine() string { return p.host.Name() }

// Log has the messages of the provider written elsewhere too. It comes before the
// provider is launched.
func (p *Provider) Log(to io.Writer) { p.process.Log(to) }

func (p *Provider) name() string { return cmp.Or(p.host.Address, "this computer") }

func compress(from io.Reader, to io.Writer) error {
	compressed := gzip.NewWriter(to)
	if _, err := io.Copy(compressed, from); err != nil {
		return err
	}
	return compressed.Close()
}

// Launch starts the program with variables added to those of the machine, and
// returns the line that tells how to speak to it.
func (p *Provider) Launch(ctx context.Context, environment []string) (string, error) {
	stop := context.AfterFunc(ctx, func() { _ = p.process.Input.Close() })
	err := json.NewEncoder(p.process.Input).Encode(agent.Launch{Environment: environment})
	line := ""
	if err == nil {
		line, err = agent.ReadLine(p.output, agent.MaxLine)
	}
	if !stop() {
		err = errors.New("it took too long, or was interrupted")
	}
	p.ended = make(chan struct{})
	if err != nil {
		defer close(p.ended)
		p.failure = p.explained(fmt.Errorf("the provider does not start on %s: %s", p.name(), excerpt(p.process.Fail(err).Error())))
		return "", p.failure
	}
	var far net.Conn
	p.near, far = net.Pipe()
	go func() {
		_, _ = io.Copy(p.process.Input, far)
		_ = p.process.Input.Close()
	}()
	go func() {
		_, _ = io.Copy(far, p.output)
		p.end()
		// What uses the connection only sees its end once the reason is known.
		_ = far.Close()
	}()
	return line, nil
}

// end waits for the end of the process, once it writes nothing more or nobody
// reads it, and tells why it ended.
func (p *Provider) end() {
	defer close(p.ended)
	_ = p.process.Input.Close()
	timer := time.AfterFunc(stopTimeout, p.kill)
	defer timer.Stop()
	_, _ = io.Copy(io.Discard, p.output)
	_ = p.process.Command.Wait()
	what := "the provider stopped on " + p.name()
	if !p.host.Local && lost(p.process.Command) {
		what = "the connection to " + p.name() + " is lost"
	}
	if text := excerpt(p.process.Messages()); text != "" {
		what += ": " + text
	}
	p.failure = p.explained(errors.New(what))
	logging.Debug("connection of a provider ended", "machine", p.host.Name(), "code", p.process.Command.ProcessState.ExitCode())
}

// explained tells whether an error comes from the connection to the machine.
func (p *Provider) explained(err error) error {
	if p.host.Local {
		return err
	}
	return explained(p.process.Command, p.host, err)
}

func (p *Provider) kill() { _ = syscall.Kill(-p.process.Command.Process.Pid, syscall.SIGKILL) }

// Connection returns the connection to the provider. There is only one.
func (p *Provider) Connection() net.Conn { return p.near }

// Failure returns why the provider ended, nil when it runs.
func (p *Provider) Failure() error {
	select {
	case <-p.ended:
		return p.failure
	default:
		return nil
	}
}

// Wait waits for the end of the provider, once launched.
func (p *Provider) Wait() { <-p.ended }

// Stop ends the provider and waits until nothing is left of it on the machine.
func (p *Provider) Stop() {
	if p.ended == nil {
		_ = p.process.Fail(nil)
		return
	}
	_ = p.process.Input.Close()
	// The machine may not answer any more.
	timer := time.AfterFunc(stopTimeout, p.kill)
	defer timer.Stop()
	<-p.ended
}

// excerpt returns the useful part of the messages of a provider: the reason of a
// crash is before a long list of functions. The logs, which can have all that the
// provider handles, are left out except the errors.
func excerpt(text string) string {
	var kept []string
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, `{"@`) {
			log := struct {
				Level   string `json:"@level"`
				Message string `json:"@message"`
			}{}
			if json.Unmarshal([]byte(line), &log) != nil || log.Level != "error" {
				continue
			}
			line = log.Message
		}
		kept = append(kept, line)
	}
	text = strings.Join(kept, "\n")
	for _, mark := range []string{"panic: ", "fatal error: "} {
		if i := strings.LastIndex("\n"+text, "\n"+mark); i >= 0 {
			text = text[i:]
			break
		}
	}
	if lines := strings.Split(text, "\n"); len(lines) > maxExcerpt {
		text = strings.Join(lines[:maxExcerpt], "\n") + "\n..."
	}
	return text
}
