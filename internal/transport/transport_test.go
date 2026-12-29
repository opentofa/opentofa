// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
)

// agents returns a file system that holds the agent of this machine.
func agents(t *testing.T) fstest.MapFS {
	t.Helper()
	program := filepath.Join(t.TempDir(), "agent")
	if out, err := exec.Command("go", "build", "-o", program, "../../cmd/tofa-agent").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	content, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	name := "agents/tofa-agent_" + runtime.GOOS + "_" + runtime.GOARCH + ".gz"
	return fstest.MapFS{name: {Data: compressed.Bytes()}}
}

// temporary makes the scripts create their directories in an empty one.
func temporary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func wantEmpty(t *testing.T, dir string) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("got %v (%v), want nothing left in %s", entries, err, dir)
	}
}

func TestDeploy(t *testing.T) {
	programs := agents(t)
	dir := temporary(t)
	// A shell that writes something when it starts does not matter.
	client, err := deploy(exec.Command("sh", "-c", "echo welcome; "+script), programs)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "motd")
	object := &resource.Object{Attributes: map[string]string{"path": path, "mode": "0644"}, Content: []byte("hello\n")}
	if _, err := client.Do(agent.Request{Operation: agent.Write, Type: "file", Object: object}); err != nil {
		t.Error(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "hello\n" {
		t.Errorf("got %q (%v)", content, err)
	}
	if err := client.Close(); err != nil {
		t.Error(err)
	}
	wantEmpty(t, dir)
}

func TestDeployFailures(t *testing.T) {
	tests := []struct{ name, script, want string }{
		{"no agent for the platform", script, "has no agent for "},
		{"refused connection", "echo Permission denied >&2; exit 255", "Permission denied"},
		{"silent end", "exit 0", "did not answer"},
		{"endless line", "head -c 100000 /dev/zero", "a line has more than 65536 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := temporary(t)
			_, err := deploy(exec.Command("sh", "-c", tt.script), fstest.MapFS{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			wantEmpty(t, dir)
		})
	}
}

func TestSSHArguments(t *testing.T) {
	if strings.Contains(script, "'") {
		t.Error("the script is given between single quotes and has one")
	}
	all := strings.Join(Connector{SSHConfig: "/lab"}.arguments(Host{Address: "-web", User: "ops", Port: 2222}), " ")
	for _, want := range []string{"BatchMode=yes", " -F /lab ", " -l ops ", " -p 2222 ", " -- -web exec sh -c '"} {
		if !strings.Contains(all, want) {
			t.Errorf("got %q, want %q in it", all, want)
		}
	}
	all = strings.Join(Connector{}.arguments(Host{Address: "web"}), " ")
	for _, option := range []string{" -F ", " -l ", " -p ", "ControlPath"} {
		if strings.Contains(all, option) {
			t.Errorf("got %q, want no%s", all, option)
		}
	}
	all = strings.Join(Connector{}.arguments(Host{Address: "web", Fresh: true}), " ")
	if !strings.Contains(all, " -o ControlPath=none ") {
		t.Errorf("got %q, want a connection that is not shared", all)
	}
}

func TestPlatform(t *testing.T) {
	for uname, want := range map[string]string{
		"Linux x86_64":  "linux_amd64",
		"Linux aarch64": "linux_arm64",
		"Darwin arm64":  "darwin_arm64",
		"Linux riscv64": "linux_riscv64",
	} {
		if got := platform(uname); got != want {
			t.Errorf("%s: got %s, want %s", uname, got, want)
		}
	}
}

func TestEndpoint(t *testing.T) {
	web := Host{Address: "web"}
	if web.Endpoint() != (Host{Address: "web", User: "ops"}).Endpoint() {
		t.Error("the user changes the machine")
	}
	for _, other := range []Host{{Address: "db"}, {Address: "web", Port: 2222}, {Local: true}} {
		if web.Endpoint() == other.Endpoint() {
			t.Errorf("%+v and %+v are the same machine", web, other)
		}
	}
}

func TestLocalMachine(t *testing.T) {
	machine, err := Connector{}.Connect(Host{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	object, err := machine.Do(agent.Request{Operation: agent.Read, Type: "file", Key: filepath.Join(t.TempDir(), "none")})
	if object != nil || err != nil {
		t.Errorf("got %v (%v), want no file", object, err)
	}
	if err := machine.Close(); err != nil {
		t.Error(err)
	}
}
