// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// TestInterruptionOfATestOnAMachine interrupts a test while a change is made on its
// machine: what it made is removed, unless it is interrupted again.
func TestInterruptionOfATestOnAMachine(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has an agent")
	}
	bin := buildWithAgent(t)
	for _, tt := range []struct {
		name    string
		signals []syscall.Signal
		// during is what waits: a change, or a removal.
		during string
		// unread tells that nobody reads the output any more.
		unread bool
		left   string
	}{
		{"once", []syscall.Signal{syscall.SIGINT}, "create", false, ""},
		{"once, by another program", []syscall.Signal{syscall.SIGTERM}, "create", false, ""},
		{"once, during the removal", []syscall.Signal{syscall.SIGINT}, "delete", false, ""},
		{"twice", []syscall.Signal{syscall.SIGINT, syscall.SIGINT}, "create", false, "a"},
		{"never, without a reader", nil, "create", true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ssh := transporttest.Install(t)
			dir, made, signs := t.TempDir(), t.TempDir(), t.TempDir()
			wait := fmt.Sprintf("touch %[1]s/started; while ! test -e %[1]s/go; do sleep 0.05; done; ", signs)
			commands := map[string]string{"create": "touch " + made + "/b", "delete": "rm " + made + "/b"}
			commands[tt.during] = wait + commands[tt.during]
			main := fmt.Sprintf(`variable "host" { type = host }
resource "file" "a" {
  host    = var.host
  path    = "%[1]s/a"
  content = ""
}
resource "command" "b" {
  host       = var.host
  depends_on = [file.a]
  creates    = "%[1]s/b"
  create     = %[2]q
  delete     = %[3]q
}
resource "file" "c" {
  host       = var.host
  depends_on = [command.b]
  path       = "%[1]s/c"
  content    = ""
}
`, made, commands["create"], commands["delete"])
			tests := "host \"web\" { address = \"192.0.2.10\" }\nrun \"a\" {\n  apply = true\n  variables { host = host.web }\n}\nrun \"next\" {\n  apply = true\n  variables { host = host.web }\n}\n"
			if err := os.Mkdir(filepath.Join(dir, "tests"), 0o700); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"main.hcl": main, "tests/a.hcl": tests} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(signs, "output")
			file, err := os.Create(output)
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(bin, "-chdir="+dir, "test", "-machine", "web=node1")
			command.Stdout, command.Stderr = file, file
			if tt.unread {
				command.Stdout, command.Stderr = writer, writer
			}
			command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			_ = writer.Close()
			defer func() { _ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }()
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(signs, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the change was not started")
				}
			}
			_ = reader.Close()
			for _, one := range tt.signals {
				// A terminal interrupts all that the command has started too.
				if err := syscall.Kill(-command.Process.Pid, one); err != nil {
					t.Fatal(err)
				}
				time.Sleep(200 * time.Millisecond)
			}
			if len(tt.signals) < 2 {
				if err := os.WriteFile(filepath.Join(signs, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_ = command.Wait()
			text, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if len(tt.signals) > 0 {
				if status := command.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != tt.signals[0] {
					t.Errorf("got %v, want the command to end with the signal\n%s", command.ProcessState, text)
				}
				if !strings.Contains(string(text), "Interrupted: ") || strings.Contains(string(text), "next") || strings.Contains(string(text), "file.c: create") && tt.during == "create" {
					t.Errorf("got %s", text)
				}
			}
			if len(tt.signals) > 1 {
				// The machine ends what it was doing.
				if err := os.WriteFile(filepath.Join(signs, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// Nobody waits for the machine then, which deletes its files alone.
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if left, err := os.ReadDir(os.Getenv("TMPDIR")); err != nil || len(left) == 0 {
					break
				}
			}
			started := len(ssh.Started(t))
			ssh.WantNothingLeft(t, started)
			left, err := filepath.Glob(filepath.Join(made, "a"))
			if err != nil || (len(left) > 0) != (tt.left != "") {
				t.Errorf("got %v (%v) on the machine, want %q\n%s", left, err, tt.left, text)
			}
			if tt.left == "" {
				if entries, err := os.ReadDir(made); err != nil || len(entries) > 0 {
					t.Errorf("got %v (%v) on the machine, want nothing\n%s", entries, err, text)
				}
			}
			if left, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "tofa-test-*")); err != nil || len(left) > 0 {
				t.Errorf("got %v (%v), want no state left", left, err)
			}
		})
	}
}
