// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"github.com/opentofa/opentofa/internal/version"
)

// TestMain keeps the tests away from the logs that the user asks for.
func TestMain(m *testing.M) {
	transporttest.Serve()
	for _, one := range os.Environ() {
		if name, _, _ := strings.Cut(one, "="); strings.HasPrefix(name, "TOFA_LOG") {
			_ = os.Unsetenv(name)
		}
	}
	providertest.Main(m)
}

// build compiles the command and returns the path of the binary.
func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tofa")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestCommand(t *testing.T) {
	bin := build(t)

	t.Run("version", func(t *testing.T) {
		out, err := exec.Command(bin, "-version").Output()
		if err != nil {
			t.Fatal(err)
		}
		if want := "tofa " + version.Version + "\non " + runtime.GOOS + "_" + runtime.GOARCH + "\n"; string(out) != want {
			t.Errorf("stdout: got %q, want %q", out, want)
		}
	})

	t.Run("validate", func(t *testing.T) {
		dir := t.TempDir()
		text := "resource \"file\" \"motd\" {\n  host = host.web1\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, "validate", dir).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("got %v, want the exit code 1", err)
		}
		if !strings.Contains(string(out), "main.hcl line 2") {
			t.Errorf("got %q, want the position of the error", out)
		}
	})

	t.Run("configurations of the lab", func(t *testing.T) {
		for _, name := range []string{"config", "cluster"} {
			command := exec.Command(bin, "validate", filepath.Join("..", "..", "lab", name))
			command.Env = append(os.Environ(), "TOFA_VAR_token="+strings.Repeat("0", 32))
			if out, err := command.CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", name, err, out)
			}
		}
	})

	t.Run("tests of the modules", func(t *testing.T) {
		modules, err := filepath.Glob(filepath.Join("..", "..", "examples", "modules", "*"))
		if err != nil || len(modules) == 0 {
			t.Fatalf("got %v and %v, want modules", modules, err)
		}
		for _, module := range modules {
			if out, err := exec.Command(bin, "-chdir="+module, "test").CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", module, err, out)
			}
		}
	})

	t.Run("documentation of the modules", func(t *testing.T) {
		modules, err := filepath.Glob(filepath.Join("..", "..", "examples", "modules", "*"))
		if err != nil || len(modules) == 0 {
			t.Fatalf("got %v and %v, want modules", modules, err)
		}
		for _, module := range modules {
			if out, err := exec.Command(bin, "-chdir="+module, "docs", "-check").CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", module, err, out)
			}
		}
	})

	t.Run("usage error", func(t *testing.T) {
		err := exec.Command(bin, "-unknown").Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("got %v, want an exit error", err)
		}
		if exit.ExitCode() != 1 {
			t.Errorf("exit code: got %d, want 1", exit.ExitCode())
		}
	})
}

// TestInterruptionStopsTheProviders interrupts the command while it waits for a
// provider, which would go on alone.
func TestInterruptionStopsTheProviders(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "tofa")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	files := map[string]string{
		"slow":     "#!/bin/sh\necho $$ >\"$0.pid.new\" && mv \"$0.pid.new\" \"$0.pid\"\nexec sleep 60\n",
		"main.hcl": "providers {\n  slow = { source = \"./slow\" }\n}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command(bin, "validate", dir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(30 * time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
		if text, err := os.ReadFile(filepath.Join(dir, "slow.pid")); err == nil {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(text))); err != nil {
				t.Fatal(err)
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the provider was not started")
		}
	}
	started := time.Now()
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	if status := command.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Errorf("got %v, want the command to end with the signal", command.ProcessState)
	}
	if waited := time.Since(started); waited > 20*time.Second {
		t.Errorf("the command took %s to stop", waited)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("got %v, want the provider to be stopped", err)
	}
}

// TestInterruptionKeepsTheObjectBeingMade interrupts the command while a
// provider makes an object, which must then be in the state.
func TestInterruptionKeepsTheObjectBeingMade(t *testing.T) {
	dir, objects := t.TempDir(), t.TempDir()
	t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
	bin := build(t)
	providertest.Link(t, dir)
	text := "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \"" + objects + "\" }\n" +
		"resource \"test_thing\" \"slow\" { name = \"slow\" }\nresource \"test_thing\" \"next\" { name = test_thing.slow.id }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	command := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve")
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(objects, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			t.Fatal("the change was not started")
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(objects, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := command.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), "interrupted: changes not made: 1") {
		t.Errorf("got %v and %q", err, stderr.String())
	}
	out, err := exec.Command(bin, "-chdir="+dir, "show", "-json").Output()
	if err != nil || !strings.Contains(string(out), `"id of slow"`) || strings.Contains(string(out), "test_thing.next") {
		t.Errorf("got %v and the state %s", err, out)
	}
}

// TestInterruptionOfAnImport interrupts the command while a provider finds the
// object: nothing is saved, and the state is no longer locked.
func TestInterruptionOfAnImport(t *testing.T) {
	dir, objects := t.TempDir(), t.TempDir()
	t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
	bin := build(t)
	providertest.Link(t, dir)
	text := "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \"" + objects + "\" }\n" +
		"resource \"test_thing\" \"slow\" { name = \"slow\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	object := `{"name":"slow","size":null,"id":"id of slow","secret":"s","rule":[]}`
	if err := os.WriteFile(providertest.Path(objects, "slow"), []byte(object), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(bin, "-chdir="+dir, "import", "test_thing.slow", "slow")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(objects, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			t.Fatal("the import was not started")
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	if status := command.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Errorf("got %v, want the command to end with the signal", command.ProcessState)
	}
	if out, err := exec.Command(bin, "-chdir="+dir, "show", "-json").Output(); err != nil || strings.Contains(string(out), "test_thing.slow") {
		t.Errorf("got %v and the state %s", err, out)
	}

	// The next one is not waited for.
	if err := os.WriteFile(filepath.Join(objects, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-chdir="+dir, "import", "test_thing.slow", "slow").CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

// TestInterruptionClosesTheTunnels ends the command in several ways while a
// provider uses a tunnel: ssh never outlives it.
func TestInterruptionClosesTheTunnels(t *testing.T) {
	bin := build(t)
	for _, tt := range []struct {
		name    string
		signals []syscall.Signal
	}{
		{"once the change is made", []syscall.Signal{syscall.SIGINT}},
		{"at once", []syscall.Signal{syscall.SIGINT, syscall.SIGINT}},
		{"killed", []syscall.Signal{syscall.SIGKILL}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ssh := transporttest.Install(t)
			dir, objects := t.TempDir(), t.TempDir()
			t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
			providertest.Link(t, dir)
			server := httptest.NewServer(http.NotFoundHandler())
			defer server.Close()
			text := "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nhost \"web\" { address = \"web\" }\n" +
				"tunnel \"api\" {\n  host = host.web\n  address = \"" + server.Listener.Addr().String() + "\"\n}\n" +
				"provider \"test\" {\n  dir = \"" + objects + "\"\n  api = tunnel.api.address\n}\n" +
				"resource \"test_thing\" \"slow\" { name = \"slow\" }\nresource \"test_thing\" \"next\" { name = test_thing.slow.id }\n"
			if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			command := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve")
			command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			// A provider whose command was killed would wait for ever.
			t.Cleanup(func() { _ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) })
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(objects, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					_ = command.Process.Kill()
					t.Fatal("the change was not started")
				}
			}
			killed := tt.signals[0] == syscall.SIGKILL
			for _, one := range tt.signals {
				// A terminal interrupts all that the command has started too.
				to := -command.Process.Pid
				if killed {
					to = command.Process.Pid
				}
				if err := syscall.Kill(to, one); err != nil {
					t.Fatal(err)
				}
				time.Sleep(200 * time.Millisecond)
			}
			if len(tt.signals) == 1 && !killed {
				for pid := range ssh.Started(t) {
					if err := syscall.Kill(pid, 0); err != nil {
						t.Errorf("got %v, want the tunnel to stay while the change is made", err)
					}
				}
			}
			if len(tt.signals) == 1 {
				if err := os.WriteFile(filepath.Join(objects, "go"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_ = command.Wait()
			if killed {
				// Nothing could delete the files.
				left, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "tofa-tunnel-*"))
				if err != nil {
					t.Fatal(err)
				}
				for _, one := range left {
					if err := os.RemoveAll(one); err != nil {
						t.Fatal(err)
					}
				}
			}
			ssh.WantNothingLeft(t, 1)
		})
	}
}

// TestInterruptionOfAHealthCheck interrupts the command while a machine is not well: it ends
// at once, and the next apply does the check.
func TestInterruptionOfAHealthCheck(t *testing.T) {
	bin := build(t)
	dir, files := t.TempDir(), t.TempDir()
	t.Setenv("TOFA_KEY_FILE", filepath.Join(dir, "key.txt"))
	text := fmt.Sprintf(`host "me" {
  connection = "local"
}
resource "file" "a" {
  host    = host.me
  path    = "%[1]s/a"
  content = "1"
}
action "health_check" "me" {
  host    = host.me
  command = "touch %[1]s/tried; test -e %[1]s/well"
  delay   = 100
  timeout = 1000
}
`, files)
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	tried := func() bool {
		_, err := os.Stat(filepath.Join(files, "tried"))
		return err == nil
	}
	command := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve", "-wave", "1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); !tried(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			t.Fatal("the machine was not checked")
		}
	}
	time.Sleep(200 * time.Millisecond)
	started := time.Now()
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil || time.Since(started) > 30*time.Second {
		t.Errorf("got %v after %s", err, time.Since(started))
	}
	if err := errors.Join(os.Remove(filepath.Join(files, "tried")), os.WriteFile(filepath.Join(files, "well"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve").CombinedOutput()
	if err != nil || !tried() || !strings.Contains(string(out), "did not finish them: me") {
		t.Errorf("%v: %s, want the check done and no lock left", err, out)
	}
}
