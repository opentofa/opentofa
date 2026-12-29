// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// fakeKey is the variable that makes this program a provider, and pidKey the one
// with the file where it tells its process and the one of its agent.
const (
	fakeKey = "TRANSPORT_TEST_PROVIDER"
	pidKey  = "TRANSPORT_TEST_PID"
)

// serveFake is a provider that sends back what it gets.
func serveFake(does string) error {
	if err := os.WriteFile(os.Getenv(pidKey), fmt.Appendf(nil, "%d %d", os.Getpid(), os.Getppid()), 0o600); err != nil {
		return err
	}
	path := filepath.Join(os.Getenv("PLUGIN_UNIX_SOCKET_DIR"), "plugin")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	fmt.Println("1|6|unix|" + path + "|grpc|")
	connection, err := listener.Accept()
	if err != nil {
		return err
	}
	if does == "crash" {
		return errors.New("a crash")
	}
	_, err = io.Copy(connection, connection)
	return err
}

const thisPlatform = runtime.GOOS + "_" + runtime.GOARCH

// sent is a provider on the machine of a test.
type sent struct {
	*testing.T
	ssh       *transporttest.SSH
	connector Connector
	program   string
	pids      string
}

func newSent(t *testing.T) *sent {
	t.Helper()
	s := &sent{T: t, ssh: transporttest.Install(t), connector: Connector{Agents: transporttest.Agents(t)}, program: filepath.Join(t.TempDir(), "provider"), pids: filepath.Join(t.TempDir(), "pids")}
	this, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s.write(s.program, "#!/bin/sh\nexec '"+this+"'\n")
	return s
}

func (s *sent) write(path, text string) {
	s.Helper()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		s.Fatal(err)
	}
}

// fake puts a program before the others of the machine.
func (s *sent) fake(name, text string) {
	s.Helper()
	bin := s.TempDir()
	s.write(filepath.Join(bin, name), "#!/bin/sh\n"+text+"\n")
	s.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func (s *sent) send(host Host, privileged bool) *Provider {
	s.Helper()
	p, err := s.connector.Send(s.Context(), host, privileged, func(platform string) (string, error) {
		if platform != thisPlatform {
			s.Errorf("got the platform %q", platform)
		}
		return s.program, nil
	})
	if err != nil {
		s.Fatal(err)
	}
	return p
}

// launch starts what was sent, which then does something.
func (s *sent) launch(p *Provider, does string) {
	s.Helper()
	line, err := p.Launch(s.Context(), []string{fakeKey + "=" + does, pidKey + "=" + s.pids})
	if err != nil {
		s.Fatal(err)
	}
	if !strings.HasPrefix(line, "1|6|unix|") {
		s.Errorf("got %q", line)
	}
}

func (s *sent) wantEcho(p *Provider, text string) {
	s.Helper()
	go func() { _, _ = io.WriteString(p.Connection(), text) }()
	got := make([]byte, len(text))
	if _, err := io.ReadFull(p.Connection(), got); err != nil || string(got) != text {
		s.Fatalf("got %d bytes and %v, want %d", len(got), err, len(text))
	}
}

// processes returns those of the provider and of its agent.
func (s *sent) processes() (provider, agent int) {
	s.Helper()
	text, err := os.ReadFile(s.pids)
	if err == nil {
		_, err = fmt.Sscan(string(text), &provider, &agent)
	}
	if err != nil {
		s.Fatal(err)
	}
	return provider, agent
}

// wantNothingLeft checks that the machine has neither a process nor a file.
func (s *sent) wantNothingLeft(connections int) {
	s.Helper()
	s.ssh.WantNothingLeft(s.T, connections)
	wantEmpty(s.T, os.Getenv("TMPDIR"))
	if _, err := os.Stat(s.pids); err == nil {
		pid, _ := s.processes()
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			s.Errorf("got %v, want no provider left", err)
		}
	}
}

func TestProvider(t *testing.T) {
	for name, tt := range map[string]struct {
		host        Host
		privileged  bool
		connections int
	}{
		"machine":               {Host{Address: "web"}, false, 1},
		"root of a machine":     {Host{Address: "web"}, true, 1},
		"root of this computer": {Host{Local: true}, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSent(t)
			asRoot := filepath.Join(t.TempDir(), "root")
			// It has neither a terminal nor somebody to answer.
			s.fake("sudo", `[ "$1 $2" = "-n --" ] || exit 9; shift 2; echo "$@" >`+asRoot+`; exec "$@"`)
			p := s.send(tt.host, tt.privileged)
			s.launch(p, "echo")
			s.wantEcho(p, "one")
			s.wantEcho(p, strings.Repeat("two\n\x00", 100_000))
			if err := p.Failure(); err != nil {
				t.Error(err)
			}
			if _, err := os.Stat(asRoot); os.Geteuid() != 0 && (err == nil) != tt.privileged {
				t.Errorf("got %v, want it to run as root: %v", err, tt.privileged)
			}
			p.Stop()
			s.wantNothingLeft(tt.connections)
		})
	}
}

// TestProviderNotLaunched stops what is only sent.
func TestProviderNotLaunched(t *testing.T) {
	s := newSent(t)
	s.send(Host{Address: "web"}, false).Stop()
	s.wantNothingLeft(1)
}

// wantEnd checks that the connection ends, and why. The reason is known as soon as
// the connection has ended.
func (s *sent) wantEnd(p *Provider, want string) {
	s.Helper()
	if _, err := io.ReadAll(p.Connection()); err != nil {
		s.Error(err)
	}
	if err := p.Failure(); err == nil || !strings.Contains(err.Error(), want) {
		s.Errorf("got %v, want %q", err, want)
	}
}

// waitEmpty waits until the machine has noticed by itself that its connection ended.
func waitEmpty() {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if left, err := os.ReadDir(os.Getenv("TMPDIR")); err != nil || len(left) == 0 {
			return
		}
	}
}

func TestProviderLost(t *testing.T) {
	s := newSent(t)
	p := s.send(Host{Address: "web"}, false)
	s.launch(p, "echo")
	s.wantEcho(p, "one")
	for pid := range s.ssh.Started(t) {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
	}
	s.wantEnd(p, "the connection to web is lost")
	waitEmpty()
	s.wantNothingLeft(1)
}

func TestProviderCrash(t *testing.T) {
	s := newSent(t)
	p := s.send(Host{Address: "web"}, false)
	s.launch(p, "crash")
	s.wantEnd(p, "the provider stopped on web: panic: a crash")
	if text := p.Failure().Error(); strings.Count(text, "\n") > maxExcerpt || strings.Contains(text, "is lost") {
		t.Errorf("got %q", text)
	}
	s.wantNothingLeft(1)

	// The provider does not outlive the agent, even when nothing can be done.
	s = newSent(t)
	p = s.send(Host{Address: "web"}, false)
	s.launch(p, "echo")
	s.wantEcho(p, "one")
	_, agent := s.processes()
	if err := syscall.Kill(agent, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	s.wantEnd(p, "the provider stopped on web")
	s.wantNothingLeft(1)
}

func TestProviderFailures(t *testing.T) {
	platform := func(string) (string, error) { return "", errors.New("no program for it") }
	for name, tt := range map[string]struct {
		host    Host
		name    string
		text    string
		program func(string) (string, error)
		want    string
	}{
		"unreachable":  {Host{Address: transporttest.Unreachable}, "none", "", nil, "cannot reach unreachable: ssh: connect to host"},
		"sudo":         {Host{Address: "web"}, "sudo", "echo a password is required >&2; exit 1", nil, "cannot send the provider to web: a password is required"},
		"no agent":     {Host{Address: "web"}, "uname", "echo Linux riscv64", nil, "this build of tofa has no agent for linux_riscv64"},
		"no program":   {Host{Address: "web"}, "none", "", platform, "no program for it"},
		"missing file": {Host{Address: "web"}, "none", "", func(string) (string, error) { return "/none", nil }, "no such file"},
		"disk":         {Host{Address: "web"}, "sudo", "head -c 5 >/dev/null; echo no space left >&2; exit 1", nil, "no space left"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSent(t)
			s.fake(tt.name, tt.text)
			if tt.program == nil {
				tt.program = func(string) (string, error) { return s.program, nil }
			}
			_, err := s.connector.Send(t.Context(), tt.host, tt.name == "sudo", tt.program)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			s.wantNothingLeft(1)
		})
	}
	t.Run("launch", func(t *testing.T) {
		s := newSent(t)
		s.write(s.program, "#!/bin/sh\necho no library >&2\nexit 3\n")
		p := s.send(Host{Address: "web"}, false)
		_, err := p.Launch(t.Context(), nil)
		if err == nil || !strings.Contains(err.Error(), "the provider does not start on web: no library\n") || !strings.Contains(err.Error(), "exit status 3") {
			t.Errorf("got %v", err)
		}
		p.Stop()
		s.wantNothingLeft(1)
	})
}

// TestProviderInterrupted ends the context at each step.
func TestProviderInterrupted(t *testing.T) {
	for step := range 3 {
		t.Run(strconv.Itoa(step), func(t *testing.T) {
			s := newSent(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if step == 0 {
				// The machine does not answer.
				s.fake("uname", "sleep 3")
				time.AfterFunc(500*time.Millisecond, cancel)
			}
			started := time.Now()
			p, err := s.connector.Send(ctx, Host{Address: "web"}, false, func(string) (string, error) {
				if step == 1 {
					cancel()
				}
				return s.program, nil
			})
			if step < 2 {
				if err == nil {
					t.Error("got no error")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				s.launch(p, "echo")
				cancel()
				s.wantEnd(p, "stopped")
			}
			if waited := time.Since(started); waited > 8*time.Second {
				t.Errorf("it took %s", waited)
			}
			waitEmpty()
			s.wantNothingLeft(1)
		})
	}
}
