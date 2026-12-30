// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// computers returns copies of a configuration whose only output is the number of
// the copy, and whose state is in the same bucket.
func computers(t *testing.T, number int) (dirs []string) {
	t.Helper()
	server := statetest.New(t)
	t.Setenv("TOFA_KEY_FILE", filepath.Join(t.TempDir(), "key.txt"))
	for i := range number {
		dir := t.TempDir()
		text := fmt.Sprintf("state \"s3\" {\n  bucket = %q\n  path = \"web\"\n  region = \"r\"\n  endpoint = %q\n}\noutput \"number\" { value = %d }\n", statetest.Name, server.URL, i+1)
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// serial returns the number of times that the state was written.
func serial(t *testing.T, bin, dir string) (number int) {
	t.Helper()
	out, err := exec.Command(bin, "-chdir="+dir, "show", "-json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct{ Serial int }
	if err := json.Unmarshal(out, &recorded); err != nil {
		t.Fatal(err)
	}
	return recorded.Serial
}

// TestAppliesAtTheSameTime has several commands change the same state: each one
// that succeeds adds to the state of the one before.
func TestAppliesAtTheSameTime(t *testing.T) {
	bin := build(t)
	dirs := computers(t, 6)
	if out, err := exec.Command(bin, "-chdir="+dirs[0], "apply", "-auto-approve").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	succeeded := 1
	var mutex sync.Mutex
	var group sync.WaitGroup
	for _, dir := range dirs[1:] {
		group.Go(func() {
			out, err := exec.Command(bin, "-chdir="+dir, "apply", "-auto-approve").CombinedOutput()
			mutex.Lock()
			defer mutex.Unlock()
			if err == nil {
				succeeded++
			} else if !strings.Contains(string(out), "is locked by ") {
				t.Errorf("%v: %s, want a lock", err, out)
			}
		})
	}
	group.Wait()
	if got := serial(t, bin, dirs[0]); got != succeeded {
		t.Errorf("the state was written %d times by %d commands", got, succeeded)
	}
}

// waiting starts an apply and returns it once it asks for a confirmation, with
// the lock.
func waiting(t *testing.T, bin, dir string) *exec.Cmd {
	t.Helper()
	command := exec.Command(bin, "-chdir="+dir, "apply")
	stdin, errIn := command.StdinPipe()
	stdout, errOut := command.StdoutPipe()
	if errIn != nil || errOut != nil {
		t.Fatal(errIn, errOut)
	}
	t.Cleanup(func() { _ = stdin.Close() })
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	for reader := bufio.NewReader(stdout); ; {
		text, err := reader.ReadString(' ')
		if err != nil {
			t.Fatal(err)
		}
		if text == "changes: " {
			return command
		}
	}
}

func TestInterruptionFreesTheLock(t *testing.T) {
	bin := build(t)
	dirs := computers(t, 2)
	command := waiting(t, bin, dirs[0])
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	if status := command.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Errorf("got %v, want the command to end with the signal", command.ProcessState)
	}
	if out, err := exec.Command(bin, "-chdir="+dirs[1], "apply", "-auto-approve").CombinedOutput(); err != nil {
		t.Errorf("%v: %s, want no lock left", err, out)
	}
}

func TestKilledCommandLeavesItsLock(t *testing.T) {
	bin := build(t)
	dirs := computers(t, 2)
	command := waiting(t, bin, dirs[0])
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	out, err := exec.Command(bin, "-chdir="+dirs[1], "apply", "-auto-approve").CombinedOutput()
	want := fmt.Sprintf("(process %d) since ", command.Process.Pid)
	id := regexp.MustCompile(`tofa force-unlock (\w+)`).FindSubmatch(out)
	if err == nil || !strings.Contains(string(out), want) || id == nil {
		t.Fatalf("got %v: %s, want who holds the lock and how to remove it", err, out)
	}
	for _, args := range [][]string{{"force-unlock", "-force", string(id[1])}, {"apply", "-auto-approve"}} {
		if out, err := exec.Command(bin, append([]string{"-chdir=" + dirs[1]}, args...)...).CombinedOutput(); err != nil {
			t.Errorf("%v: %v: %s", args, err, out)
		}
	}
}

// stackInBucket writes a stack whose states are in a bucket: the unit slow lasts until
// the test lets it end, next depends on it, and other does not.
func stackInBucket(t *testing.T) (live, objects string) {
	t.Helper()
	server := statetest.New(t)
	t.Setenv("TOFA_KEY_FILE", filepath.Join(t.TempDir(), "key.txt"))
	parent, objects := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		"slow":  "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \"" + objects + "\" }\nresource \"test_thing\" \"slow\" { name = \"slow\" }\n",
		"other": "output \"a\" { value = 1 }\n",
		"live": fmt.Sprintf("state \"s3\" {\n  bucket = %q\n  path = \"web\"\n  region = \"r\"\n  endpoint = %q\n}\n", statetest.Name, server.URL) +
			"unit \"slow\" { source = \"../slow\" }\nunit \"other\" { source = \"../other\" }\nunit \"next\" {\n  source = \"../other\"\n  depends_on = [unit.slow]\n}\n",
	} {
		if err := errors.Join(os.Mkdir(filepath.Join(parent, name), 0o700), os.WriteFile(filepath.Join(parent, name, "main.hcl"), []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	providertest.Link(t, filepath.Join(parent, "slow"))
	return filepath.Join(parent, "live"), objects
}

// TestInterruptionOfAStack interrupts the command while a unit makes an object: it ends
// and is saved, what comes after it is not started, and no state stays locked.
func TestInterruptionOfAStack(t *testing.T) {
	bin := build(t)
	live, objects := stackInBucket(t)
	var stderr strings.Builder
	command := exec.Command(bin, "-chdir="+live, "apply", "-auto-approve")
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
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), "Not done: ") || strings.Count(stderr.String(), "waiting for the changes under way") != 1 {
		t.Errorf("got %v and %q", err, stderr.String())
	}
	if out, err := exec.Command(bin, "-chdir="+live, "show", "-json", "-unit", "slow").Output(); err != nil || !strings.Contains(string(out), `"id of slow"`) {
		t.Errorf("got %v and the state %s", err, out)
	}
	if out, err := exec.Command(bin, "-chdir="+live, "apply", "-auto-approve").CombinedOutput(); err != nil {
		t.Errorf("%v: %s, want no lock left", err, out)
	}
}

// TestInterruptionOfAQuestionFreesAllTheLocks interrupts a stack while a unit asks and
// others wait for their turn.
func TestInterruptionOfAQuestionFreesAllTheLocks(t *testing.T) {
	bin := build(t)
	live, objects := stackInBucket(t)
	command := waiting(t, bin, live)
	// The other unit has its lock too.
	time.Sleep(300 * time.Millisecond)
	if err := command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	if status := command.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Errorf("got %v, want the command to end with the signal", command.ProcessState)
	}
	if err := os.WriteFile(filepath.Join(objects, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-chdir="+live, "apply", "-auto-approve").CombinedOutput(); err != nil {
		t.Errorf("%v: %s, want no lock left", err, out)
	}
}
