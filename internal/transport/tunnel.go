// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
)

const (
	// tunnelMark is what the machine writes once the connection is open.
	tunnelMark = "tofa-tunnel"
	// tunnelScript waits for the end of its input: the connection ends with this
	// process, even when it is killed.
	tunnelScript = "echo " + tunnelMark + "; exec cat >/dev/null"
	// refusedMark is in what ssh writes when the machine could not connect.
	refusedMark = "open failed: "

	// forwardTimeout is how long ssh has to answer to a request of this computer,
	// and stopTimeout how long it has to stop.
	forwardTimeout = 15 * time.Second
	stopTimeout    = 5 * time.Second
	// reasonDelay is how long to wait for the reason of a connection that ends.
	reasonDelay = 250 * time.Millisecond
)

var errTunnelClosed = errors.New("the tunnel is closed")

// Tunnel is an address of this computer that leads to one that a machine
// reaches. The first connection to it opens the one of ssh, which carries all
// of them.
type Tunnel struct {
	connector Connector
	host      Host
	// expect returns the host with the keys that its machine has now, nil for those of the
	// host. reached is this host, once ssh was started.
	expect   func(Host) Host
	reached  Host
	target   string
	listener net.Listener
	context  context.Context
	cancel   context.CancelFunc
	// group counts what runs for the tunnel.
	group sync.WaitGroup
	once  sync.Once
	// tried tells that ssh was started, whether or not it reached the machine.
	tried atomic.Bool
	// directory holds the sockets of ssh. It is set, with what follows, once ssh
	// was started: ended is closed when ssh stops, and refused gets the
	// reasons of the connections that the machine could not make.
	directory string
	command   *exec.Cmd
	ended     chan struct{}
	refused   chan string
	messages  *lines
	// broken is why nothing can go through the tunnel any more.
	broken error

	// mutex protects what follows.
	mutex sync.Mutex
	open  map[net.Conn]bool
	// failure is why the last connection failed, nil when it did not.
	failure error
}

// Tunnel returns a tunnel to an address, such as 127.0.0.1:6443, as the machine
// of a host sees it. It must be closed. The machine is only reached once
// something connects to the tunnel: expect tells then which keys it has, as it may have been
// restarted since. It is nil for those of the host.
func (c Connector) Tunnel(host Host, target string, expect func(Host) Host) (*Tunnel, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t := &Tunnel{connector: c, host: host, expect: expect, target: target, listener: listener, open: map[net.Conn]bool{}}
	t.context, t.cancel = context.WithCancel(context.Background())
	t.group.Go(t.accept)
	return t, nil
}

// Address returns the address of this computer.
func (t *Tunnel) Address() string { return t.listener.Addr().String() }

// Err returns why the last connection failed, nil when it did not.
func (t *Tunnel) Err() error {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.failure
}

// Reach opens the connection of ssh before anything needs it.
func (t *Tunnel) Reach() error {
	done := make(chan error, 1)
	t.group.Go(func() {
		t.begin()
		if t.broken != nil {
			t.report(t.broken)
		}
		done <- t.broken
	})
	return <-done
}

// Tried tells whether the machine was reached, or could not be.
func (t *Tunnel) Tried() bool { return t.tried.Load() }

func (t *Tunnel) begin() {
	t.once.Do(func() {
		t.broken = t.start()
		t.tried.Store(true)
	})
}

// Close ends the connections and ssh, and waits for their end.
func (t *Tunnel) Close() {
	t.cancel()
	_ = t.listener.Close()
	t.mutex.Lock()
	for one := range t.open {
		_ = one.Close()
	}
	t.mutex.Unlock()
	t.group.Wait()
	if t.directory != "" {
		_ = os.RemoveAll(t.directory)
	}
}

func (t *Tunnel) accept() {
	for {
		local, err := t.listener.Accept()
		if err != nil {
			if t.context.Err() != nil {
				return
			}
			// Such as too many open files: what is open may end.
			time.Sleep(10 * time.Millisecond)
			continue
		}
		t.group.Go(func() {
			logging.Trace("connection to a tunnel", "machine", t.host.Name(), "target", t.target)
			err := t.relay(local)
			if t.context.Err() == nil && err != nil {
				logging.Debug("connection to a tunnel failed", "machine", t.host.Name(), "target", t.target, logging.Failure(err))
				t.report(err)
			}
			// What uses the tunnel only sees the end once its reason is known.
			t.forget(local)
		})
	}
}

func (t *Tunnel) report(err error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.failure = err
}

// keep has a connection closed with the tunnel. It tells whether the tunnel is
// still open.
func (t *Tunnel) keep(one net.Conn) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.open[one] = true
	return t.context.Err() == nil
}

func (t *Tunnel) forget(one net.Conn) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	delete(t.open, one)
	_ = one.Close()
}

// relay carries a connection until one of its ends closes it.
func (t *Tunnel) relay(local net.Conn) error {
	if !t.keep(local) {
		return errTunnelClosed
	}
	if t.begin(); t.broken != nil {
		return t.broken
	}
	remote, err := net.Dial("unix", t.socket())
	if err != nil {
		return t.reason(nil, fmt.Errorf("the connection to %s is lost: %w", t.host.Address, err))
	}
	defer t.forget(remote)
	if !t.keep(remote) {
		return errTunnelClosed
	}
	// left is closed once this computer has nothing more to send.
	left := make(chan struct{})
	t.group.Go(func() {
		_, _ = io.Copy(remote, &ending{Reader: local, ended: sync.OnceFunc(func() { close(left) })})
		_ = remote.(*net.UnixConn).CloseWrite()
	})
	first := make([]byte, 4096)
	n, err := remote.Read(first)
	if n > 0 {
		t.report(nil)
		if _, err := local.Write(first[:n]); err == nil {
			_, _ = io.Copy(local, remote)
		}
		err = nil
	}
	select {
	case <-left:
		// It ended by itself.
		return nil
	default:
	}
	if n > 0 {
		// The machine can end what it had accepted, unless ssh did.
		return t.reason(nil, nil)
	}
	return t.reason(t.refused, fmt.Errorf("%s closed the connection to %s without an answer: %w", t.host.Address, t.target, err))
}

// ending calls a function when a reader has nothing more to give. The end of a copy
// does not tell it: the copy also ends when the other side is closed.
type ending struct {
	io.Reader
	ended func()
}

func (e *ending) Read(into []byte) (int, error) {
	n, err := e.Reader.Read(into)
	if err != nil {
		e.ended()
	}
	return n, err
}

// reason returns why a connection ended, or the given error when it is not
// known.
func (t *Tunnel) reason(refused <-chan string, otherwise error) error {
	select {
	case <-t.ended:
		return explained(t.command, t.reached, fmt.Errorf("the connection to %s is lost%s", t.host.Address, t.messages.after()))
	case text := <-refused:
		if strings.Contains(text, "prohibited") {
			return fmt.Errorf("the SSH server of %s refuses a tunnel to %s: %s", t.host.Address, t.target, text)
		}
		return fmt.Errorf("%s cannot reach %s: %s", t.host.Address, t.target, text)
	case <-time.After(reasonDelay):
		return otherwise
	}
}

// socket is where ssh listens for the connections to carry.
func (t *Tunnel) socket() string { return filepath.Join(t.directory, "api") }

// start opens the connection of ssh. The configuration of the user may open
// other tunnels: the options of ssh leave them out, with those of its command
// line. This one is thus asked once ssh runs, through its control socket.
func (t *Tunnel) start() error {
	begun := time.Now()
	logging.Debug("opening a tunnel", "machine", t.host.Name(), "target", t.target)
	var err error
	if t.directory, err = os.MkdirTemp("", "tofa-tunnel-"); err != nil {
		return err
	}
	control := filepath.Join(t.directory, "ssh")
	if t.reached = t.host; t.expect != nil {
		t.reached = t.expect(t.host)
	}
	arguments, err := t.connector.checked(t.reached, t.connector.tunnelArguments(t.host, control))
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", t.host.Address, err)
	}
	ready := make(chan struct{})
	t.ended, t.refused = make(chan struct{}), make(chan string, 1)
	t.messages = &lines{found: func(line string) {
		if _, text, ok := strings.Cut(line, refusedMark); ok {
			select {
			case t.refused <- text:
			default:
			}
		}
	}}
	command := t.ssh(arguments)
	t.command = command
	command.Stderr = t.messages
	opened := sync.OnceFunc(func() { close(ready) })
	command.Stdout = &lines{found: func(line string) {
		if line == tunnelMark {
			opened()
		}
	}}
	if _, err = command.StdinPipe(); err != nil {
		return err
	}
	if err = command.Start(); err != nil {
		return err
	}
	t.group.Go(func() {
		defer close(t.ended)
		_ = command.Wait()
	})
	select {
	case <-ready:
	case <-t.ended:
		text := cmp.Or(strings.TrimPrefix(t.messages.after(), ": "), "ssh stopped without telling why")
		return fmt.Errorf("cannot reach %s: %w", t.host.Address, explained(command, t.reached, silent{errors.New(text)}))
	}
	bounded, cancel := context.WithTimeout(t.context, forwardTimeout)
	defer cancel()
	if out, err := exec.CommandContext(bounded, "ssh", "-F", "none", "-S", control, "-O", "forward", "-L", t.socket()+":"+t.target, "--", t.host.Address).CombinedOutput(); err != nil {
		return fmt.Errorf("cannot open a tunnel through %s: %w: %s", t.host.Address, err, bytes.TrimSpace(out))
	}
	logging.Info("tunnel open", "machine", t.host.Name(), "target", t.target, logging.Since(begun))
	return nil
}

// ssh returns the command, which stops with the tunnel. It has its own group, with
// the programs that it starts: an interruption typed in the terminal would
// otherwise stop it before what uses it.
func (t *Tunnel) ssh(arguments []string) *exec.Cmd {
	command := exec.CommandContext(t.context, "ssh", arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGTERM) }
	command.WaitDelay = stopTimeout
	return command
}

// tunnelArguments returns the arguments of the ssh of a tunnel, which has its own
// connection. It writes, unlike the others, why the machine refuses to connect.
func (c Connector) tunnelArguments(host Host, control string) []string {
	host.Fresh = false
	arguments := append([]string{"-M", "-S", control, "-o", "ControlPersist=no", "-o", "LogLevel=INFO"}, c.options(host)...)
	return append(arguments, remoteCommand(host, tunnelScript)...)
}

// lines calls a function with each line that a process writes, and keeps the
// end of them.
type lines struct {
	found func(string)

	mutex sync.Mutex
	text  []byte
	// rest is the start of a line that has no end yet.
	rest []byte
}

const linesSize = 4096

func (l *lines) Write(text []byte) (int, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.text = append(l.text, text...)
	l.text = bytes.Clone(l.text[max(0, len(l.text)-linesSize):])
	l.rest = append(l.rest, text...)
	for {
		line, rest, ok := bytes.Cut(l.rest, []byte("\n"))
		if !ok {
			l.rest = bytes.Clone(l.rest[max(0, len(l.rest)-linesSize):])
			return len(text), nil
		}
		l.found(strings.TrimSpace(string(line)))
		l.rest = rest
	}
}

// after returns the text to put after a message, empty when there is none.
func (l *lines) after() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if text := strings.TrimSpace(string(l.text)); text != "" {
		return ": " + text
	}
	return ""
}
