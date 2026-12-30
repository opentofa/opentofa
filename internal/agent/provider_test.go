// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeKey is the variable that makes this program a provider, which does what its
// value tells.
const fakeKey = "AGENT_TEST_PROVIDER"

// serveFake is a provider that sends back what it gets.
func serveFake(does string) error {
	path := filepath.Join(os.Getenv("PLUGIN_UNIX_SOCKET_DIR"), "plugin")
	if does == "elsewhere" {
		path = filepath.Join(os.Getenv("AGENT_TEST_DIRECTORY"), "plugin")
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("AGENT_TEST_DIRECTORY"), "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	switch does {
	case "mute":
		time.Sleep(time.Minute)
	case "other":
		fmt.Println("hello")
		time.Sleep(time.Minute)
	case "network":
		fmt.Println("1|6|tcp|127.0.0.1:1234|grpc|")
		time.Sleep(time.Minute)
	case "long":
		fmt.Println(strings.Repeat("a", MaxLine+1))
		return errors.New("too long")
	case "broken":
		return errors.New("no such thing")
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	fmt.Println("1|6|unix|" + path + "|grpc|")
	fmt.Println("this is not for the connection")
	connection, err := listener.Accept()
	if err != nil {
		return err
	}
	if does == "crash" {
		_, _ = connection.Write([]byte("last words"))
		return errors.New("a crash")
	}
	_, _ = io.Copy(connection, connection)
	if does == "stubborn" {
		time.Sleep(time.Minute)
	}
	return nil
}

// provided is a provider that Provide runs.
type provided struct {
	*testing.T
	directory, seen string
	in              *os.File
	out             *bufio.Reader
	ended           chan error
}

// provide sends a provider, which is this program, without starting it.
func provide(t *testing.T) *provided {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The path of a socket is short.
	directory, err := os.MkdirTemp("", "tofa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	fromTest, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, toTest, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &provided{T: t, directory: directory, seen: t.TempDir(), in: in, out: bufio.NewReader(out), ended: make(chan error, 1)}
	go func() {
		err := Provide(directory, fromTest, toTest, os.Stderr)
		_, _ = fromTest.Close(), toTest.Close()
		p.ended <- err
	}()
	var content bytes.Buffer
	compressed := gzip.NewWriter(&content)
	_, _ = fmt.Fprintf(compressed, "#!/bin/sh\nexec '%s'\n", program)
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	p.send(content.String())
	p.wantLine(ProviderReady)
	return p
}

func (p *provided) send(text string) {
	p.Helper()
	if _, err := io.WriteString(p.in, text); err != nil {
		p.Fatal(err)
	}
}

func (p *provided) wantLine(start string) {
	p.Helper()
	if line, err := ReadLine(p.out, MaxLine); err != nil || !strings.HasPrefix(line, start) {
		p.Fatalf("got %q and %v, want %q", line, err, start)
	}
}

// start starts the provider, which then does something.
func (p *provided) start(does string) {
	p.Helper()
	text, err := json.Marshal(Launch{Environment: []string{fakeKey + "=" + does, "AGENT_TEST_DIRECTORY=" + p.seen}})
	if err != nil {
		p.Fatal(err)
	}
	p.send(string(text) + "\n")
}

// end waits for the end of Provide, and checks that the provider is gone.
func (p *provided) end() error {
	p.Helper()
	var err error
	select {
	case err = <-p.ended:
	case <-time.After(20 * time.Second):
		p.Fatal("it does not end")
	}
	if text, readErr := os.ReadFile(filepath.Join(p.seen, "pid")); readErr == nil {
		pid, convErr := strconv.Atoi(string(text))
		if convErr != nil {
			p.Fatal(convErr)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			p.Errorf("got %v, want no provider left", err)
		}
	}
	return err
}

func (p *provided) wantEcho(text string) {
	p.Helper()
	p.send(text)
	got := make([]byte, len(text))
	if _, err := io.ReadFull(p.out, got); err != nil || string(got) != text {
		p.Fatalf("got %q and %v, want %q", got, err, text)
	}
}

func TestProvide(t *testing.T) {
	for _, does := range []string{"echo", "stubborn"} {
		t.Run(does, func(t *testing.T) {
			p := provide(t)
			p.start(does)
			p.wantLine("1|6|unix|" + p.directory + "/plugin|grpc|")
			p.wantEcho("one\n")
			p.wantEcho(strings.Repeat("two\x00", 10_000))
			_ = p.in.Close()
			if err := p.end(); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestProvideNothing ends the input before each step.
func TestProvideNothing(t *testing.T) {
	p := provide(t)
	_ = p.in.Close()
	if err := p.end(); err != nil {
		t.Error(err)
	}

	p = provide(t)
	p.start("mute")
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(p.seen, "pid")); err == nil {
			break
		}
	}
	_ = p.in.Close()
	if err := p.end(); err != nil {
		t.Error(err)
	}

	directory := t.TempDir()
	err := Provide(directory, strings.NewReader("\x1f\x8b"), io.Discard, os.Stderr)
	if err == nil || !strings.Contains(err.Error(), "cannot receive the provider") {
		t.Errorf("got %v", err)
	}
}

func TestProvideFailures(t *testing.T) {
	for does, want := range map[string]string{
		"broken":    "the provider stopped before it was ready: exit status 1",
		"other":     `does not start as a provider does: "hello"`,
		"network":   `listens on "tcp" "127.0.0.1:1234"`,
		"elsewhere": "not on a socket of its own directory",
		"long":      "the provider stopped before it was ready",
	} {
		t.Run(does, func(t *testing.T) {
			p := provide(t)
			p.start(does)
			if err := p.end(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want %q", err, want)
			}
		})
	}
}

// TestProvideCrash has the last answer of a provider before the end of its
// connection.
func TestProvideCrash(t *testing.T) {
	p := provide(t)
	p.start("crash")
	p.wantLine("1|")
	if rest, err := io.ReadAll(p.out); err != nil || string(rest) != "last words" {
		t.Errorf("got %q and %v", rest, err)
	}
	if err := p.end(); err == nil || err.Error() != "the provider stopped: exit status 1" {
		t.Errorf("got %v", err)
	}
}
