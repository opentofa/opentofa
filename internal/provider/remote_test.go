// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider_test

import (
	"context"
	"debug/elf"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// send sends a provider to a machine, without starting it.
func send(t *testing.T, program string) *transport.Provider {
	t.Helper()
	sent, err := transport.Connector{Agents: transporttest.Agents(t)}.Send(t.Context(), transport.Host{Address: "web"}, false, func(string) (string, error) { return program, nil })
	if err != nil {
		t.Fatal(err)
	}
	return sent
}

// here returns the provider of this computer, which is not configured.
func here(t *testing.T, program string) *provider.Provider {
	t.Helper()
	p, err := provider.Start(t.Context(), program)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestProviderOnAMachine(t *testing.T) {
	dir := t.TempDir()
	providertest.LinkAs(t, dir, "test")
	for version, program := range map[string]string{"version 5": filepath.Join(dir, "terraform-provider-test"), "version 6": providertest.Link6(t, t.TempDir())} {
		t.Run(version, func(t *testing.T) {
			ssh := transporttest.Install(t)
			p, err := provider.StartOn(t.Context(), send(t, program), here(t, program))
			if err != nil {
				t.Fatal(err)
			}
			objects := t.TempDir()
			config := cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal(objects), "api": cty.NullVal(cty.String)})
			check(t, p.Configure(t.Context(), config))
			made := create(t, p, declare("a", cty.NumberIntVal(1), 80))
			if got := made.Value.GetAttr("id"); !got.RawEquals(cty.StringVal("id of a")) {
				t.Errorf("got %#v", got)
			}
			if _, err := os.Stat(providertest.Path(objects, "a")); err != nil {
				t.Error(err)
			}
			if err := p.Failure(); err != nil {
				t.Error(err)
			}
			p.Close()
			ssh.WantNothingLeft(t, 1)
		})
	}
}

func TestProviderOnAMachineLost(t *testing.T) {
	ssh := transporttest.Install(t)
	dir := t.TempDir()
	providertest.LinkAs(t, dir, "test")
	program := filepath.Join(dir, "terraform-provider-test")
	p, err := provider.StartOn(t.Context(), send(t, program), here(t, program))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for pid := range ssh.Started(t) {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
	}
	diags := p.Configure(t.Context(), cty.ObjectVal(map[string]cty.Value{"dir": cty.StringVal(dir), "api": cty.NullVal(cty.String)}))
	wantError(t, diags, "Unavailable")
	if err := p.Failure(); err == nil || !strings.Contains(err.Error(), "the connection to web is lost") {
		t.Errorf("got %v", err)
	}
}

// hostile is a machine that answers what it wants.
type hostile struct {
	line        string
	environment []string
	near, far   net.Conn
	ended       chan struct{}
	once        sync.Once
}

func newHostile(line string) *hostile {
	h := &hostile{line: line, ended: make(chan struct{})}
	h.near, h.far = net.Pipe()
	return h
}

func (h *hostile) Launch(_ context.Context, environment []string) (string, error) {
	h.environment = environment
	return h.line, nil
}
func (h *hostile) Connection() net.Conn { return h.near }
func (h *hostile) Machine() string      { return "hostile" }
func (h *hostile) Log(io.Writer)        {}
func (h *hostile) Failure() error       { return nil }
func (h *hostile) Wait()                { <-h.ended }
func (h *hostile) Stop() {
	h.once.Do(func() {
		_ = h.far.Close()
		close(h.ended)
	})
}

func TestHostileMachine(t *testing.T) {
	t.Setenv("TOKEN_OF_THIS_COMPUTER", "secret")
	program := providertest.Program(t)
	known := here(t, program)
	for name, tt := range map[string]struct{ line, want string }{
		"other program": {"hello", "Unrecognized remote plugin message: hello"},
		"no version":    {"1|4|unix|/etc/passwd|grpc|", "incompatible API version"},
		"not a server":  {"1|5|unix|/etc/passwd|grpc|", "does not look like a TLS handshake"},
	} {
		t.Run(name, func(t *testing.T) {
			machine := newHostile(tt.line)
			go func() { _, _ = io.WriteString(machine.far, strings.Repeat("\x1b[2J", 1000)) }()
			go func() { _, _ = io.Copy(io.Discard, machine.far) }()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			_, err := provider.StartOn(ctx, machine, known)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			select {
			case <-machine.ended:
			default:
				t.Error("it is not stopped")
			}
			if !slices.ContainsFunc(machine.environment, func(one string) bool { return strings.HasPrefix(one, "PLUGIN_CLIENT_CERT=") }) {
				t.Errorf("got %q, want a certificate", machine.environment)
			}
			for _, one := range machine.environment {
				if !strings.HasPrefix(one, "PLUGIN_") && !strings.HasPrefix(one, "TF_PLUGIN_MAGIC_COOKIE=") {
					t.Errorf("the machine gets %q", one)
				}
			}
		})
	}
}

func TestAnswersThatAreRefused(t *testing.T) {
	ssh := transporttest.Install(t)
	dir := t.TempDir()
	providertest.LinkAs(t, dir, "test")
	providertest.LinkAs(t, dir, "other")
	program := filepath.Join(dir, "terraform-provider-test")
	_, err := provider.StartOn(t.Context(), send(t, filepath.Join(dir, "terraform-provider-other")), here(t, program))
	if err == nil || !strings.Contains(err.Error(), "does not have the same types") {
		t.Errorf("got %v", err)
	}
	provider.LimitAnswers(t, 100)
	_, err = provider.StartOn(t.Context(), send(t, program), here(t, program))
	if err == nil || !strings.Contains(err.Error(), "larger than max") {
		t.Errorf("got %v", err)
	}
	ssh.WantNothingLeft(t, 2)
}

func TestCheckProgram(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("this program is not one for a machine")
	}
	dir := t.TempDir()
	text, script := filepath.Join(dir, "text"), filepath.Join(dir, "script")
	for path, content := range map[string]string{text: "text", script: "#!/bin/sh\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := map[string]string{"amd64": "arm64", "arm64": "amd64"}[runtime.GOARCH]
	processor := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[runtime.GOARCH]
	for _, tt := range []struct{ path, platform, want string }{
		{providertest.Program(t), "linux_" + runtime.GOARCH, ""},
		{providertest.Program(t), "linux_" + other, "is not a program for linux_" + other + ": it is for the processor " + strings.TrimPrefix(processor.String(), "EM_")},
		{script, "linux_amd64", ""},
		{text, "linux_amd64", "text is not a program for linux_amd64"},
		{filepath.Join(dir, "none"), "linux_amd64", "no such file"},
	} {
		err := provider.CheckProgram(tt.path, tt.platform)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.path, err, tt.want)
		}
	}
}
