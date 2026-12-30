// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

func TestMain(m *testing.M) {
	if does := os.Getenv(fakeKey); does != "" {
		if err := serveFake(does); err != nil {
			panic(err)
		}
		return
	}
	transporttest.Main(m)
}

// api starts a server that answers hello, and returns its address.
func api(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

// get returns the answer of the server at an address, on a new connection.
func get(address string) (string, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 30 * time.Second}
	response, err := client.Get("http://" + address)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	text, err := io.ReadAll(response.Body)
	return string(text), err
}

func tunnel(t *testing.T, c Connector, host Host, target string) *Tunnel {
	t.Helper()
	opened, err := c.Tunnel(host, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	return opened
}

func TestTunnel(t *testing.T) {
	ssh := transporttest.Install(t)
	opened := tunnel(t, Connector{SSHConfig: "/lab"}, Host{Address: "web", User: "ops", Port: 2222}, api(t))
	if host, _, err := net.SplitHostPort(opened.Address()); err != nil || host != "127.0.0.1" {
		t.Errorf("got the address %s, want one of this computer only", opened.Address())
	}
	if started := ssh.Started(t); len(started) > 0 {
		t.Errorf("got %v, want no connection before it is needed", started)
	}
	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			if text, err := get(opened.Address()); err != nil || text != "hello" {
				t.Errorf("got %q and %v", text, err)
			}
		})
	}
	group.Wait()
	if err := opened.Err(); err != nil {
		t.Error(err)
	}
	// It is reached with the same checks as for its agent.
	for _, arguments := range ssh.Started(t) {
		all, usual := strings.Join(arguments, " "), Connector{SSHConfig: "/lab"}.options(Host{Address: "web", User: "ops", Port: 2222})
		if !strings.Contains(all, strings.Join(usual, " ")) {
			t.Errorf("got %q, want the usual options in it", all)
		}
	}
	opened.Close()
	ssh.WantNothingLeft(t, 1)
	if _, err := get(opened.Address()); err == nil {
		t.Error("the tunnel is still open")
	}
}

func TestTunnelNeverUsed(t *testing.T) {
	ssh := transporttest.Install(t)
	tunnel(t, Connector{}, Host{Address: transporttest.Unreachable}, "127.0.0.1:6443").Close()
	ssh.WantNothingLeft(t, 0)
}

func TestTunnelFailures(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	go func() {
		for {
			one, err := silent.Accept()
			if err != nil {
				return
			}
			_ = one.Close()
		}
	}()
	tests := []struct{ name, host, target, want string }{
		{"unreachable machine", transporttest.Unreachable, "127.0.0.1:1", "cannot reach unreachable: ssh: connect to host unreachable port 22: No route to host"},
		{"refused tunnel", transporttest.Closed, "127.0.0.1:1", "the SSH server of closed refuses a tunnel to 127.0.0.1:1: administratively prohibited"},
		{"nothing listens", "web", "127.0.0.1:1", "web cannot reach 127.0.0.1:1: connect failed: Connection refused"},
		{"no answer", "web", silent.Addr().String(), "without an answer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssh := transporttest.Install(t)
			opened := tunnel(t, Connector{}, Host{Address: tt.host}, tt.target)
			for range 2 {
				if text, err := get(opened.Address()); err == nil {
					t.Errorf("got %q, want an error", text)
				}
				if err := opened.Err(); err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("got %v, want %q", err, tt.want)
				}
			}
			opened.Close()
			ssh.WantNothingLeft(t, 1)
		})
	}
}

// TestTunnelBeforeTheServer uses a tunnel before something listens at its end,
// then once it does.
func TestTunnelBeforeTheServer(t *testing.T) {
	ssh := transporttest.Install(t)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	target := reserved.Addr().String()
	_ = reserved.Close()
	opened := tunnel(t, Connector{}, Host{Address: "web"}, target)
	if _, err := get(opened.Address()); err == nil || opened.Err() == nil {
		t.Errorf("got %v and %v, want errors", err, opened.Err())
	}
	listener, err := net.Listen("tcp", target)
	if err != nil {
		t.Skipf("another program took the port: %v", err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Minute}}
	server.Start()
	defer server.Close()
	if _, err := get(opened.Address()); err != nil || opened.Err() != nil {
		t.Errorf("got %v and %v, want no error left", err, opened.Err())
	}
	opened.Close()
	ssh.WantNothingLeft(t, 1)
}

// TestTunnelLost stops ssh while a connection is open.
func TestTunnelLost(t *testing.T) {
	ssh := transporttest.Install(t)
	opened := tunnel(t, Connector{}, Host{Address: "web"}, api(t))
	connection, err := net.Dial("tcp", opened.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	if _, err := fmt.Fprint(connection, "GET / HTTP/1.1\r\nHost: web\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	for pid := range ssh.Started(t) {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = io.Copy(io.Discard, connection)
	const want = "the connection to web is lost"
	if err := opened.Err(); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
	// It is not opened again: what used it already failed.
	if _, err := get(opened.Address()); err == nil {
		t.Error("the tunnel still works")
	}
	if err := opened.Err(); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
	opened.Close()
	ssh.WantNothingLeft(t, 1)
}

// TestTunnelClosedWhileUsed closes a tunnel whose connections are still open.
func TestTunnelClosedWhileUsed(t *testing.T) {
	ssh := transporttest.Install(t)
	opened := tunnel(t, Connector{}, Host{Address: "web"}, api(t))
	if _, err := get(opened.Address()); err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("tcp", opened.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	started := time.Now()
	opened.Close()
	if waited := time.Since(started); waited > stopTimeout {
		t.Errorf("the tunnel took %s to close", waited)
	}
	if err := opened.Err(); err != nil {
		t.Errorf("got %v, want no error for what was closed on purpose", err)
	}
	ssh.WantNothingLeft(t, 1)
}

func TestTunnelArguments(t *testing.T) {
	if strings.Contains(tunnelScript, "'") {
		t.Error("the script is given between single quotes and has one")
	}
	arguments := Connector{}.tunnelArguments(Host{Address: "web", Fresh: true}, "/control")
	// The first value of an option is the one that ssh uses.
	if first := slices.IndexFunc(arguments, func(one string) bool { return strings.HasPrefix(one, "LogLevel=") }); arguments[first] != "LogLevel=INFO" {
		t.Errorf("got %q, want what tells why a tunnel is refused", arguments)
	}
	all := strings.Join(arguments, " ")
	for _, want := range []string{"-M -S /control ", "BatchMode=yes", "ControlPersist=no", "ClearAllForwardings=yes", " -- web exec sh -c '"} {
		if !strings.Contains(all, want) {
			t.Errorf("got %q, want %q in it", all, want)
		}
	}
	if strings.Contains(all, "ControlPath") {
		t.Errorf("got %q, want its own connection", all)
	}
}
