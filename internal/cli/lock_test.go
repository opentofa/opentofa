// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// TestLockOptions checks what the commands do while another one holds the lock of the state,
// on this computer and in a bucket.
func TestLockOptions(t *testing.T) {
	lockPause = 10 * time.Millisecond
	defer func() { lockPause = time.Second }()
	for _, where := range []string{"here", "bucket"} {
		t.Run(where, func(t *testing.T) {
			server := statetest.New(t)
			dir, path := managed(t)
			var bucket *state.Bucket
			if where == "bucket" {
				text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
				if err != nil {
					t.Fatal(err)
				}
				rewrite(t, dir, stateBlock(server)+string(text))
				at, err := placeOf(newSource(dir))
				if err != nil {
					t.Fatal(err)
				}
				bucket = at.bucket
			}
			saved, err := state.Open(dir, os.Getenv("TOFA_KEY_FILE"), bucket)
			if err != nil {
				t.Fatal(err)
			}
			unlock, err := saved.Lock()
			if err != nil {
				t.Fatal(err)
			}
			_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
			wantContains(t, stderr, "locked by")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-lock-timeout=30ms")
			wantContains(t, stderr, "waiting for 30ms at most")
			wantContains(t, stderr, "locked by")
			_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-lock-timeout=soon")
			wantContains(t, stderr, "it is a duration")
			wantAbsent(t, path)

			_, stderr = run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-lock=false")
			wantContains(t, stderr, "the state is not locked")
			wantText(t, path, "hello\n")
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "list")
			wantContains(t, stdout, "file.motd")

			go func() {
				time.Sleep(50 * time.Millisecond)
				_ = unlock()
			}()
			run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-lock-timeout=20s")
			wantAbsent(t, path)
		})
	}
}

// TestWithoutLockNothingIsReplacedUnseen checks that a state in a bucket that changed since it
// was read stays, even without the lock.
func TestWithoutLockNothingIsReplacedUnseen(t *testing.T) {
	server := statetest.New(t)
	dir, path := managed(t)
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, stateBlock(server)+string(text))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	rewrite(t, dir, stateBlock(server)+strings.Replace(string(text), "hello", "bye", 1))
	// The server only refuses what is sent on condition that the state is the one that was read.
	server.Answers(func(request *http.Request, name string) statetest.Answer {
		if request.Method == http.MethodPut && name == "web/state.age" {
			return statetest.Changed
		}
		return statetest.Normal
	})
	run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-lock=false")
	wantText(t, path, "bye\n")
	server.Answers(nil)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan")
	wantContains(t, stderr, "tofa push")
}

func TestInitAndTheStateThatMoved(t *testing.T) {
	server := statetest.New(t)
	dir, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	content, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, stateBlock(server)+string(content))
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "init")
	wantContains(t, stderr, "init -migrate-state")
	wantContains(t, stderr, "init -reconfigure")
	run(t, ExitOK, "", "-chdir="+dir, "init", "-backend=false")
	for _, args := range [][]string{{"-migrate-state", "-reconfigure"}, {"-backend=false", "-force-copy"}, {"-lock=false"}} {
		run(t, ExitError, "", append([]string{"-chdir=" + dir, "init"}, args...)...)
	}

	stdout, stderr := run(t, ExitError, "no\n", "-chdir="+dir, "init", "-migrate-state")
	wantContains(t, stdout, "The state is on this computer. Type yes to move it")
	wantContains(t, stderr, "the state is not moved")
	stdout, _ = run(t, ExitError, "yes\n", "-chdir="+dir, "init", "-migrate-state", "-input=false")
	wantContains(t, stdout, "nothing is asked with -json or -input=false")
	run(t, ExitError, "", "-chdir="+dir, "plan")

	// The former state stays, and the configuration starts with the one of the bucket.
	_, stderr = run(t, ExitOK, "", "-chdir="+dir, "init", "-reconfigure")
	wantContains(t, stderr, "the state that is on this computer stays there")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, stdout, "Plan: 1 to adopt.")
	if _, err := os.Stat(filepath.Join(dir, ".tofa", "state.age")); err != nil {
		t.Errorf("got %v, want the former state to stay", err)
	}
	rewrite(t, dir, string(content))
	run(t, ExitOK, "", "-chdir="+dir, "init", "-reconfigure")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "state", "list")
	wantContains(t, stdout, "file.motd")
	rewrite(t, dir, stateBlock(server)+string(content))
	stdout, _ = run(t, ExitOK, "yes\n", "-chdir="+dir, "init", "-migrate-state")
	wantContains(t, stdout, "It is now where the configuration keeps it")
}

func TestInputFalse(t *testing.T) {
	dir, path := managed(t)
	stdout, _ := run(t, ExitError, "yes\n", "-chdir="+dir, "apply", "-input=false")
	if !regexp.MustCompile("file.motd on me: create(.|\n)*nothing is asked").MatchString(stdout) {
		t.Errorf("got %q", stdout)
	}
	wantAbsent(t, path)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-input=false", "-auto-approve")
	run(t, ExitError, "yes\n", "-chdir="+dir, "destroy", "-input=false")
	wantText(t, path, "hello\n")
}

// TestLockTimeoutIsADuration also counts for the commands that do not lock the state.
func TestLockTimeoutIsADuration(t *testing.T) {
	for _, command := range []string{"apply", "plan"} {
		_, stderr := run(t, ExitError, "", command, "-lock-timeout=soon")
		wantContains(t, stderr, "it is a duration")
	}
}
