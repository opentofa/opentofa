// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// buildWithAgent compiles the command with the agent of this computer, as make build
// does, without writing it among the sources.
func buildWithAgent(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	replaced := map[string]string{}
	for name, file := range transporttest.Agents(t) {
		path := filepath.Join(dir, filepath.Base(name))
		if err := os.WriteFile(path, file.Data, 0o600); err != nil {
			t.Fatal(err)
		}
		place, err := filepath.Abs(filepath.Join("..", "..", "internal", "transport", name))
		if err != nil {
			t.Fatal(err)
		}
		replaced[place] = path
	}
	text, err := json.Marshal(map[string]any{"Replace": replaced})
	if err != nil {
		t.Fatal(err)
	}
	overlay, bin := filepath.Join(dir, "overlay.json"), filepath.Join(dir, "tofa")
	if err := os.WriteFile(overlay, text, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-overlay", overlay, "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// TestInterruptionOfAProviderOnAMachine ends the command in several ways while a
// provider makes an object on a machine: nothing of it is left there.
func TestInterruptionOfAProviderOnAMachine(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has an agent")
	}
	bin := buildWithAgent(t)
	for _, tt := range []struct {
		name string
		// start replaces the program of the machine.
		start   string
		signals []syscall.Signal
		saved   bool
	}{
		{"once the change is made", "", []syscall.Signal{syscall.SIGINT}, true},
		{"at once", "", []syscall.Signal{syscall.SIGINT, syscall.SIGINT}, false},
		{"killed", "", []syscall.Signal{syscall.SIGKILL}, false},
		{"while it starts", "touch OBJECTS/started\nexec sleep 60\n", []syscall.Signal{syscall.SIGINT}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ssh := transporttest.Install(t)
			dir, objects := t.TempDir(), t.TempDir()
			t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
			providertest.Link(t, dir)
			program := "echo $$ >OBJECTS/pid\n" + strings.ReplaceAll(tt.start, "OBJECTS", objects) + "exec '" + providertest.Program(t) + "'\n"
			text := "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nhost \"web\" { address = \"web\" }\n" +
				"provider \"test\" {\n  run_on = host.web\n  dir = \"" + objects + "\"\n}\n" +
				"resource \"test_thing\" \"slow\" { name = \"slow\" }\nresource \"test_thing\" \"next\" { name = test_thing.slow.id }\n"
			for name, content := range map[string]string{"main.hcl": text, "terraform-provider-test_linux_" + runtime.GOARCH: "#!/bin/sh\n" + strings.ReplaceAll(program, "OBJECTS", objects)} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			command := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve")
			command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			// The provider of this computer outlives a command that is killed.
			defer func() { _ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }()
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(objects, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the change was not started")
				}
			}
			for _, one := range tt.signals {
				// A terminal interrupts all that the command has started too.
				to := -command.Process.Pid
				if one == syscall.SIGKILL {
					to = command.Process.Pid
				}
				if err := syscall.Kill(to, one); err != nil {
					t.Fatal(err)
				}
				time.Sleep(200 * time.Millisecond)
			}
			if tt.saved {
				if err := os.WriteFile(filepath.Join(objects, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_ = command.Wait()
			if tt.signals[0] == syscall.SIGKILL {
				// The provider of this computer has its own files, which nothing could
				// delete. Those of the machine are in the directory of the agent.
				mine, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "plugin-dir*"))
				if err != nil || len(mine) > 1 {
					t.Errorf("got %v and %v", mine, err)
				}
				for _, one := range mine {
					if err := os.RemoveAll(one); err != nil {
						t.Fatal(err)
					}
				}
				// Nobody waits for the machine, which deletes its files alone.
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if left, err := os.ReadDir(os.Getenv("TMPDIR")); err != nil || len(left) == 0 {
						break
					}
				}
			}
			waitForTheEnd(t, filepath.Join(objects, "pid"))
			ssh.WantNothingLeft(t, 1)
			out, err := exec.Command(bin, "-chdir="+dir, "show", "-json").CombinedOutput()
			if got := strings.Contains(string(out), `"id of slow"`); err != nil || got != tt.saved || strings.Contains(string(out), "test_thing.next") {
				t.Errorf("got %v and the state %s", err, out)
			}
		})
	}
}

// waitForTheEnd waits for the end of the process whose number is in a file.
func waitForTheEnd(t *testing.T, path string) {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the provider is still on the machine")
		}
	}
}
