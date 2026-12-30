// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package transporttest is an ssh for the tests: the test program starts itself
// in its place. It reaches this computer, whatever the host, and does what the
// tunnels need.
package transporttest

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

// The hosts that do not work: one cannot be reached, and the other refuses the
// tunnels.
const (
	Unreachable = "unreachable"
	Closed      = "closed"
)

// recordKey is the variable with the directory where each ssh writes its
// arguments, in a file whose name is its process.
const recordKey = "TRANSPORTTEST_DIRECTORY"

// Main runs the tests, or ssh when the test program was started as it.
func Main(m *testing.M) {
	Serve()
	os.Exit(m.Run())
}

// Serve is for a package that has its own TestMain: it never returns when the
// test program was started as ssh.
func Serve() {
	if filepath.Base(os.Args[0]) != "ssh" {
		return
	}
	if err := serve(os.Args[1:]); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(255)
	}
	os.Exit(0)
}

// SSH is the ssh of a test.
type SSH struct{ directory string }

// Install puts ssh first among the programs of the test, and of those it starts.
// Its temporary directories are in an empty one.
func Install(t *testing.T) *SSH {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(program, filepath.Join(bin, "ssh")); err != nil {
		t.Fatal(err)
	}
	// The path of a socket is short.
	short, err := os.MkdirTemp("", "ssh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	s := &SSH{directory: t.TempDir()}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMPDIR", short)
	t.Setenv(recordKey, s.directory)
	return s
}

// Started returns the arguments of the connections opened so far, by process.
func (s *SSH) Started(t *testing.T) map[int][]string {
	t.Helper()
	entries, err := os.ReadDir(s.directory)
	if err != nil {
		t.Fatal(err)
	}
	started := map[int][]string{}
	for _, entry := range entries {
		text, err := os.ReadFile(filepath.Join(s.directory, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue // It is being written.
		}
		started[pid] = strings.Split(string(text), "\x00")
	}
	return started
}

// WantNothingLeft checks how many connections were opened, that none is left, and
// neither are their files.
func (s *SSH) WantNothingLeft(t *testing.T, opened int) {
	t.Helper()
	started := s.Started(t)
	if len(started) != opened {
		t.Errorf("got %d connections of ssh, want %d", len(started), opened)
	}
	for pid := range started {
		gone := func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
		for deadline := time.Now().Add(5 * time.Second); !gone() && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		if !gone() {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("the process %d of ssh is still there", pid)
		}
	}
	for _, pattern := range []string{"tofa-tunnel-*", "tmp.*", "plugin-dir*"} {
		find := func() ([]string, error) { return filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), pattern)) }
		left, err := find()
		// A machine removes them on its own once its connection is lost.
		for deadline := time.Now().Add(5 * time.Second); len(left) > 0 && time.Now().Before(deadline); left, err = find() {
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil || len(left) > 0 {
			t.Errorf("got %v and %v, want nothing left", left, err)
		}
	}
}

// serve is ssh: a connection that listens on its control socket, a request to it, or
// the settings of a host.
func serve(arguments []string) error {
	option := func(name string) string {
		if i := slices.Index(arguments, name); i >= 0 && i+1 < len(arguments) {
			return arguments[i+1]
		}
		return ""
	}
	last := slices.Index(arguments, "--")
	if last < 0 || last+1 >= len(arguments) {
		return errors.New("no host is given")
	}
	if option("-O") == "forward" {
		return request(option("-S"), option("-L"))
	}
	if slices.Contains(arguments, "-G") {
		_, err := fmt.Println("hostkeyalgorithms ssh-ed25519-cert-v01@openssh.com,ssh-ed25519")
		return err
	}
	if err := record(arguments); err != nil {
		return err
	}
	host := arguments[last+1]
	if host == Unreachable {
		return fmt.Errorf("ssh: connect to host %s port 22: No route to host", host)
	}
	if path := option("-S"); path != "" {
		control, err := net.Listen("unix", path)
		if err != nil {
			return err
		}
		go accept(control, host)
	}
	command := exec.Command("sh", "-c", arguments[len(arguments)-1])
	// The machine only sees the end of ssh, and the other way round.
	command.Stdout, command.Stderr = struct{ io.Writer }{os.Stdout}, struct{ io.Writer }{os.Stderr}
	input, err := command.StdinPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(input, os.Stdin)
		_ = input.Close()
	}()
	err = command.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		os.Exit(exit.ExitCode())
	}
	return err
}

// agent builds the agent of this computer once.
var agent = sync.OnceValues(func() ([]byte, error) {
	directory, err := os.MkdirTemp("", "agent")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(directory) }()
	program := filepath.Join(directory, "agent")
	build := exec.Command("go", "build", "-o", program, "github.com/opentofa/opentofa/cmd/tofa-agent")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build: %w: %s", err, out)
	}
	content, err := os.ReadFile(program)
	if err != nil {
		return nil, err
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err = writer.Write(content); err == nil {
		err = writer.Close()
	}
	return compressed.Bytes(), err
})

// Agents returns the agent of this computer, as this program embeds those of the
// machines once they are built.
func Agents(t *testing.T) fstest.MapFS {
	t.Helper()
	content, err := agent()
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"agents/tofa-agent_" + runtime.GOOS + "_" + runtime.GOARCH + ".gz": {Data: content}}
}

func record(arguments []string) error {
	path := filepath.Join(os.Getenv(recordKey), strconv.Itoa(os.Getpid()))
	if err := os.WriteFile(path+".new", []byte(strings.Join(arguments, "\x00")), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// request asks for a tunnel, given as SOCKET:HOST:PORT.
func request(control, tunnel string) error {
	connection, err := net.Dial("unix", control)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintln(connection, tunnel); err != nil {
		return err
	}
	answer, err := io.ReadAll(connection)
	if err == nil && len(answer) > 0 {
		err = errors.New(string(answer))
	}
	return err
}

func accept(control net.Listener, host string) {
	for {
		connection, err := control.Accept()
		if err != nil {
			return
		}
		line, _ := bufio.NewReader(connection).ReadString('\n')
		socket, target, _ := strings.Cut(strings.TrimSpace(line), ":")
		listener, err := net.Listen("unix", socket)
		if err != nil {
			_, _ = fmt.Fprint(connection, err)
		} else {
			go forward(listener, host, target)
		}
		_ = connection.Close()
	}
}

func forward(listener net.Listener, host, target string) {
	for {
		local, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = local.Close() }()
			if host == Closed {
				_, _ = fmt.Fprintln(os.Stderr, "channel 2: open failed: administratively prohibited: open failed")
				return
			}
			remote, err := net.Dial("tcp", target)
			if err != nil {
				_, _ = fmt.Fprintln(os.Stderr, "channel 2: open failed: connect failed: Connection refused")
				return
			}
			go func() {
				_, _ = io.Copy(remote, local)
				_ = remote.(*net.TCPConn).CloseWrite()
			}()
			_, _ = io.Copy(local, remote)
			_ = remote.Close()
		}()
	}
}
