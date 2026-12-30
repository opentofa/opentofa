// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// scripted puts a script in the place of ssh.
func scripted(t *testing.T, text string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\n"+text+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func wantUnreachable(t *testing.T, err error, want, isLost bool) {
	t.Helper()
	var unreachable *Unreachable
	if found := errors.As(err, &unreachable); err == nil || found != want || found && unreachable.Lost != isLost {
		t.Errorf("got %#v, want an error of a machine that is unreachable: %t, lost: %t", err, want, isLost)
	}
}

func TestUnreachable(t *testing.T) {
	const through = "Connection closed by UNKNOWN port 65535"
	for _, tt := range []struct {
		name, text string
		code       int
		want       bool
	}{
		{"off", "ssh: connect to host 10.0.0.9 port 22: No route to host", 255, true},
		{"filtered", "ssh: connect to host web port 2222: Connection timed out", 255, true},
		{"no server", "ssh: connect to host web port 22: Connection refused\r", 255, true},
		{"no network", "ssh: connect to host web port 22: Network is unreachable", 255, true},
		{"hung", "Connection timed out during banner exchange\nConnection to 10.0.0.9 port 22 timed out", 255, true},
		{"off behind another one", "channel 0: open failed: connect failed: No route to host\nstdio forwarding failed\n" + through, 255, true},
		{"behind one that is off", "ssh: connect to host bastion port 22: No route to host\n" + through, 255, true},
		{"after a warning", "Warning: something\nssh: connect to host web port 22: No route to host", 255, true},
		{"unknown name", "ssh: Could not resolve hostname web: Name or service not known", 255, false},
		{"refused user", "ops@web: Permission denied (publickey).", 255, false},
		{"another key", "@@@@@@@@@@@\n@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\nHost key verification failed.", 255, false},
		{"unknown key", "No ED25519 host key is known for web and you have requested strict checking.\nHost key verification failed.", 255, false},
		{"wrong configuration", "/etc/ssh_config: line 3: Bad configuration option: x", 255, false},
		{"closed", "Connection closed by 10.0.0.9 port 22", 255, false},
		{"tunnel refused", "channel 0: open failed: administratively prohibited: open failed\n" + through, 255, false},
		{"nothing told", "", 255, false},
		{"written by the machine", "ssh: connect to host web port 22: No route to host", 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scripted(t, fmt.Sprintf("cat >&2 <<'END'\n%s\nEND\nexit %d", tt.text, tt.code))
			host := Host{Address: "web"}
			_, err := Connector{}.Connect(host)
			wantUnreachable(t, err, tt.want, false)
			if !strings.Contains(err.Error(), strings.TrimSpace(tt.text)) {
				t.Errorf("got %q, want what ssh wrote", err)
			}
			_, err = Connector{}.Send(t.Context(), host, false, nil)
			wantUnreachable(t, err, tt.want, false)
			opened := tunnel(t, Connector{}, host, "127.0.0.1:1")
			if opened.Tried() {
				t.Error("the tunnel was already tried")
			}
			wantUnreachable(t, opened.Reach(), tt.want, false)
			wantUnreachable(t, opened.Err(), tt.want, false)
			if !opened.Tried() {
				t.Error("the tunnel was not tried")
			}
		})
	}
}

// TestLostWhileSending loses the connection once the machine has answered.
func TestLostWhileSending(t *testing.T) {
	for code, want := range map[int]bool{255: true, 1: false} {
		scripted(t, fmt.Sprintf("echo \"tofa-platform $(uname -sm)\"; read -r size; echo 'client_loop: send disconnect: Broken pipe' >&2; exit %d", code))
		_, err := Connector{Agents: transporttest.Agents(t)}.Connect(Host{Address: "web"})
		wantUnreachable(t, err, want, true)
	}
}

// TestLostMachine stops ssh, then the agent, while the machine is used.
func TestLostMachine(t *testing.T) {
	ssh := transporttest.Install(t)
	connector := Connector{Agents: transporttest.Agents(t)}
	read := agent.Request{Operation: agent.Read, Type: "file", Key: filepath.Join(t.TempDir(), "none")}
	for _, stopped := range []string{"ssh", "agent"} {
		machine, err := connector.Connect(Host{Address: "web"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := machine.Do(read); err != nil {
			t.Fatal(err)
		}
		process := machine.(*remote).command.Process
		if stopped == "ssh" {
			err = process.Kill()
		} else {
			// The input of the agent ends: it stops, and ssh with it.
			err = machine.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		_, err = machine.Do(read)
		wantUnreachable(t, err, stopped == "ssh", true)
		_ = machine.Close()
	}
	ssh.WantNothingLeft(t, 2)
}

// TestRefusedKey has a server without an expected key: it is there, whatever else ssh
// writes.
func TestRefusedKey(t *testing.T) {
	host := Host{Address: "web", Keys: otherKey}
	for name, text := range map[string]string{
		"another key":   "tofa-host-key ED25519 SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB\nssh: connect to host web port 22: No route to host",
		"wrong setting": "",
	} {
		t.Run(name, func(t *testing.T) {
			settings := "echo hostkeyalgorithms ssh-ed25519; exit 0"
			if text == "" {
				settings = "echo 'ssh: connect to host web port 22: No route to host' >&2; exit 255"
			}
			scripted(t, "[ \"$1\" != -G ] || { "+settings+"; }\ncat >&2 <<'END'\n"+text+"\nEND\nexit 255")
			_, err := Connector{}.Connect(host)
			wantUnreachable(t, err, false, false)
			var refused *Refused
			if errors.As(err, &refused) != (text != "") {
				t.Errorf("got %#v", err)
			}
			_, err = Connector{}.Send(t.Context(), host, false, nil)
			wantUnreachable(t, err, false, false)
			wantUnreachable(t, tunnel(t, Connector{}, host, "127.0.0.1:1").Reach(), false, false)
		})
	}
	// With the expected key, the machine can still be off.
	scripted(t, "[ \"$1\" != -G ] || { echo hostkeyalgorithms ssh-ed25519; exit 0; }\necho 'ssh: connect to host web port 22: No route to host' >&2; exit 255")
	_, err := Connector{}.Connect(host)
	wantUnreachable(t, err, true, false)
}
