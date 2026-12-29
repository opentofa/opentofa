// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin/runner"
	"google.golang.org/grpc"

	"github.com/opentofa/opentofa/internal/logging"
)

// maxAnswer is the largest answer accepted from a machine. The schemas of the
// largest providers have some tens of megabytes.
var maxAnswer = 256 << 20

// closeDelay is how long a machine has to stop its provider.
const closeDelay = 5 * time.Second

// Remote is the program of a provider that was sent to a machine.
type Remote interface {
	// Launch starts the program with variables, and returns the line that tells how
	// to speak to it.
	Launch(ctx context.Context, environment []string) (string, error)
	// Connection returns the connection to the program, once launched.
	Connection() net.Conn
	// Failure returns why the program ended, nil when it runs.
	Failure() error
	// Wait waits for the end of the program, once launched, and Stop ends it.
	Wait()
	Stop()
	// Machine names the machine, for the logs.
	Machine() string
	// Log has the messages of the program written somewhere too.
	Log(to io.Writer)
}

// StartOn runs a program that was sent to a machine, which it stops when it fails.
// The declarations are read with the schemas of the same provider on this
// computer: the machine cannot give other ones.
func StartOn(ctx context.Context, remote Remote, here *Provider) (*Provider, error) {
	config := settings(here.name, "machine", remote.Machine())
	// The variables of this computer, which may hold secrets, are not those of the
	// machine.
	config.SkipHostEnv = true
	logs := logging.ProviderWriter("provider", here.name, "machine", remote.Machine())
	if logs != nil {
		remote.Log(logs)
	}
	config.RunnerFunc = func(_ hclog.Logger, command *exec.Cmd, _ string) (runner.Runner, error) {
		return &remoteRunner{Remote: remote, environment: append(command.Env, logging.ProviderEnvironment()...)}, nil
	}
	config.GRPCDialOptions = append(config.GRPCDialOptions,
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return remote.Connection(), nil }),
		// The only connection must not be closed when nothing uses it for a while.
		grpc.WithIdleTimeout(0),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxAnswer)),
	)
	p, err := open(ctx, here.name, config, remote, logs)
	if err == nil && !p.sameTypes(here) {
		p.Close()
		err = errors.New("the provider on the machine does not have the same types as the one of this computer: both must come from the same version")
	}
	if err != nil {
		// It may be why.
		failure := remote.Failure()
		remote.Stop()
		if failure != nil && !strings.Contains(err.Error(), failure.Error()) {
			err = fmt.Errorf("%w: %w", failure, err)
		}
		return nil, err
	}
	return p, nil
}

// sameTypes tells whether two providers have the same schemas.
func (p *Provider) sameTypes(other *Provider) bool {
	return reflect.DeepEqual(p.Config, other.Config) && reflect.DeepEqual(p.Resources, other.Resources) && reflect.DeepEqual(p.Data, other.Data)
}

// Failure returns why a provider that runs on a machine ended, nil when it still
// runs or when it runs on this computer.
func (p *Provider) Failure() error {
	if p.remote == nil {
		return nil
	}
	return p.remote.Failure()
}

// remoteRunner gives a remote program to the library of the providers.
type remoteRunner struct {
	Remote
	environment []string
	line        string
}

func (r *remoteRunner) Start(ctx context.Context) (err error) {
	r.line, err = r.Launch(ctx, r.environment)
	return err
}

func (r *remoteRunner) Stdout() io.ReadCloser {
	return io.NopCloser(strings.NewReader(r.line + "\n"))
}

// Stderr is empty: the messages are those of the failure.
func (*remoteRunner) Stderr() io.ReadCloser { return io.NopCloser(strings.NewReader("")) }

func (*remoteRunner) Diagnose(context.Context) string { return "" }

func (*remoteRunner) Name() string { return "remote" }

func (*remoteRunner) ID() string { return "remote" }

func (r *remoteRunner) Wait(context.Context) error {
	r.Remote.Wait()
	return nil
}

func (r *remoteRunner) Kill(context.Context) error {
	r.Stop()
	return nil
}

// PluginToHost keeps an address that nothing connects to: the connection is there.
func (*remoteRunner) PluginToHost(string, string) (network, address string, err error) {
	return "unix", "remote", nil
}

func (*remoteRunner) HostToPlugin(network, address string) (pluginNetwork, pluginAddress string, err error) {
	return network, address, nil
}

// machines are the processors by the name that Go gives to them.
var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

// CheckProgram tells whether a program can run on a platform, such as linux_amd64.
// It accepts a script, and only knows the platforms that an agent has.
func CheckProgram(path, platform string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	start := make([]byte, 2)
	if _, err := io.ReadFull(file, start); err == nil && string(start) == "#!" {
		return nil
	}
	_, processor, _ := strings.Cut(platform, "_")
	program, err := elf.NewFile(file)
	if err != nil {
		return fmt.Errorf("%s is not a program for %s", path, platform)
	}
	if program.Machine != machines[processor] {
		return fmt.Errorf("%s is not a program for %s: it is for the processor %s", path, platform, strings.TrimPrefix(program.Machine.String(), "EM_"))
	}
	return nil
}
