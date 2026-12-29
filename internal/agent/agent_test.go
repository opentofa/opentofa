// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/resource"
)

// connect returns a client whose server runs in the test process.
func connect(t *testing.T, server *Server) *Client {
	t.Helper()
	// These pipes have a buffer, as a connection has.
	toServer, fromClient, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	toClient, fromServer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(toServer, fromServer)
		_ = fromServer.Close()
	}()
	process := &Process{Command: exec.Command("true"), Input: fromClient, Output: toClient, errors: &tail{}}
	client, err := process.Client()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = fromClient.Close()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	return client
}

func TestRequests(t *testing.T) {
	root := t.TempDir()
	client := connect(t, &Server{Root: root})
	want := &resource.Object{Attributes: map[string]string{"path": "/motd", "mode": "0600"}, Content: []byte("\x00hello\n")}
	read := Request{Operation: Read, Type: "file", Key: "/motd"}

	if got, err := client.Do(read); err != nil || got != nil {
		t.Fatalf("got %v (%v), want no file", got, err)
	}
	if _, err := client.Do(Request{Operation: Write, Type: "file", Object: want}); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Do(read); err != nil || !got.Satisfies(want) {
		t.Errorf("got %v (%v), want %v", got, err, want)
	}
	if _, err := client.Do(Request{Operation: Delete, Type: "file", Key: "/motd"}); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Do(read); err != nil || got != nil {
		t.Errorf("got %v (%v), want no file", got, err)
	}
}

func TestRequestErrors(t *testing.T) {
	client := connect(t, &Server{Root: t.TempDir()})
	tests := []struct {
		request Request
		want    string
	}{
		{Request{Operation: Read, Type: "fil"}, "unknown resource type"},
		{Request{Operation: "move", Type: "file"}, "unknown operation"},
		{Request{Operation: Write, Type: "file"}, "nothing to write"},
		{Request{Operation: Read, Type: "file", Key: "/"}, "not a regular file"},
		{Request{Operation: Run, Type: "file"}, "unknown action type"},
		{Request{Operation: Run, Type: "command"}, "no arguments"},
		{Request{Operation: Run, Type: "command", Object: &resource.Object{}}, "running system"},
	}
	var unanswered *resource.Unanswered
	if _, err := connect(t, &Server{Root: "/"}).Do(Request{Operation: Read, Type: "command", Key: "exit 75"}); !errors.As(err, &unanswered) || unanswered.Reason != "sh: exit status 75" {
		t.Errorf("got %v, want no answer", err)
	}
	// The same agent answers after each error.
	for _, tt := range tests {
		if _, err := client.Do(tt.request); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%+v: got %v, want %q", tt.request, err, tt.want)
		}
	}
}

func TestPrivilegedRequestsAreElevated(t *testing.T) {
	root, elevatedRoot := t.TempDir(), t.TempDir()
	count := 0
	client := connect(t, &Server{Root: root, Elevate: func() (*Client, error) {
		count++
		return connect(t, &Server{Root: elevatedRoot}), nil
	}})
	write := func(path string, privileged bool) {
		t.Helper()
		object := &resource.Object{Attributes: map[string]string{"path": path, "mode": "0644"}}
		if _, err := client.Do(Request{Operation: Write, Type: "file", Object: object, Privileged: privileged}); err != nil {
			t.Fatal(err)
		}
	}
	write("/plain", false)
	if count != 0 {
		t.Error("a plain request started an elevated agent")
	}
	write("/secret", true)
	write("/other", true)
	if count != 1 {
		t.Errorf("got %d elevated agents, want 1", count)
	}
	for path, root := range map[string]string{"plain": root, "secret": elevatedRoot, "other": elevatedRoot} {
		if found, err := filepath.Glob(filepath.Join(root, path)); err != nil || len(found) != 1 {
			t.Errorf("%s: got %v (%v), want it under %s", path, found, err, root)
		}
	}
}

func TestProcessThatFails(t *testing.T) {
	tests := []struct{ name, script, want string }{
		{"with a message", "echo no way >&2; exit 1", "no way"},
		{"without a message", "exit 1", "did not start"},
		{"another version", `echo '{"version":"0.0.0-other"}'`, "has the version 0.0.0-other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			process, err := Start(exec.Command("sh", "-c", tt.script))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := process.Client(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPruneNeedsATypeThatBringsOthers(t *testing.T) {
	_, err := Execute(t.TempDir(), Request{Operation: Prune, Type: "file", Brought: []string{"a"}})
	if err == nil || !strings.Contains(err.Error(), "nothing comes with a file") {
		t.Errorf("got %v, want an error", err)
	}
}

// The expressions reach the type that compares texts, and a wrong one is an error.
func TestErasedExpressions(t *testing.T) {
	root := t.TempDir()
	client := connect(t, &Server{Root: root})
	for _, tt := range []struct {
		expressions []string
		want        string
	}{{nil, "only managed on a running system"}, {[]string{"[0-9"}, "missing closing ]"}, {[]string{"a*"}, "empty text"}} {
		_, err := client.Do(Request{Operation: Read, Type: "nftables", Key: "inet a", Erased: tt.expressions})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %q", tt.expressions, err, tt.want)
		}
	}
}

func TestTailOfTheMessages(t *testing.T) {
	line := strings.Repeat("a", 99) + "\n"
	messages := &tail{}
	for range tailSize / len(line) * 2 {
		_, _ = messages.Write([]byte(line))
	}
	got := messages.String()
	if first, _, _ := strings.Cut(got, "\n"); len(first) != 99 || len(got) > tailSize {
		t.Errorf("got %d bytes that start with %q, want whole lines", len(got), first)
	}
	// There is nothing else to tell.
	alone := &tail{}
	_, _ = alone.Write([]byte(strings.Repeat("a", tailSize+1) + "\n"))
	if got := alone.String(); len(got) != tailSize-1 {
		t.Errorf("got %d bytes", len(got))
	}
}
