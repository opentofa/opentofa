// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/opentofa/opentofa/internal/resource"
)

// A guard is another process of the machine, which undoes a change unless it
// is told in time that the machine can still be reached. It has a directory:
// renaming it decides, once, whether the change stays or is undone.
const (
	guardPrefix = "tofa-guard-"
	guardPlan   = "plan.json"
	guardReady  = "ready"
	guardNow    = "now"
	guardError  = "error"
	undone      = ".undone"
	confirmed   = ".confirmed"

	guardStart = 10 * time.Second
	guardPause = 100 * time.Millisecond
	undoTime   = 2 * time.Minute
)

// guarded is what a guard has to do.
type guarded struct {
	Root    string
	Seconds int
	Undo    []Request
}

// guards returns the directory of the guards. That of root is emptied when
// the machine starts.
func guards() string {
	if os.Geteuid() == 0 {
		return "/run"
	}
	return os.TempDir()
}

// startGuard starts a guard and returns its directory once it is ready.
func startGuard(root string, request Request) (_ *resource.Object, err error) {
	directory, err := os.MkdirTemp(guards(), guardPrefix)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(directory))
		}
	}()
	plan, err := json.Marshal(guarded{Root: root, Seconds: request.Seconds, Undo: request.Undo})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(directory, guardPlan), plan, 0o600); err != nil {
		return nil, err
	}
	// The file of the program may already be removed. Its own session keeps
	// the guard alive when the connection ends.
	command := exec.Command("/proc/self/exe", "--guard", directory)
	command.Dir = "/"
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	for limit := time.After(guardStart); ; {
		if _, err := os.Stat(filepath.Join(directory, guardReady)); err == nil {
			return &resource.Object{Attributes: map[string]string{"guard": directory}}, nil
		}
		select {
		case err := <-exited:
			return nil, fmt.Errorf("the guard of the change stopped: %w", errors.Join(err, errors.New("nothing was changed")))
		case <-limit:
			return nil, errors.Join(errors.New("the guard of the change did not start: nothing was changed"), command.Process.Kill())
		case <-time.After(guardPause):
		}
	}
}

// Guard waits for the confirmation of a change, and undoes it without one.
func Guard(directory string) error {
	signal.Ignore(syscall.SIGHUP)
	text, err := os.ReadFile(filepath.Join(directory, guardPlan))
	if err != nil {
		return err
	}
	var plan guarded
	if err := json.Unmarshal(text, &plan); err != nil {
		return err
	}
	deadline := time.Now().Add(time.Duration(plan.Seconds) * time.Second)
	if err := os.WriteFile(filepath.Join(directory, guardReady), nil, 0o600); err != nil {
		return err
	}
	for time.Now().Before(deadline) {
		if _, err := os.Stat(directory); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if _, err := os.Stat(filepath.Join(directory, guardNow)); err == nil {
			break
		}
		time.Sleep(guardPause)
	}
	if err := os.Rename(directory, directory+undone); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var errs []error
	for _, request := range plan.Undo {
		if _, err := Execute(plan.Root, request); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return errors.Join(err, os.WriteFile(filepath.Join(directory+undone, guardError), []byte(err.Error()), 0o600))
	}
	return os.RemoveAll(directory + undone)
}

func checkGuard(directory string) error {
	if filepath.Dir(directory) != filepath.Clean(guards()) || !strings.HasPrefix(filepath.Base(directory), guardPrefix) || strings.Contains(filepath.Base(directory), ".") {
		return fmt.Errorf("%q is not a guard", directory)
	}
	return nil
}

// confirm keeps the change of a guard.
func confirm(directory string) error {
	if err := checkGuard(directory); err != nil {
		return err
	}
	if err := os.Rename(directory, directory+confirmed); errors.Is(err, fs.ErrNotExist) {
		return errors.New("it is too late to keep the change: it was undone")
	} else if err != nil {
		return err
	}
	return os.RemoveAll(directory + confirmed)
}

// undo makes a guard undo its change at once, and waits for the end.
func undo(directory string) error {
	if err := checkGuard(directory); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, guardNow), nil, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for deadline := time.Now().Add(undoTime); time.Now().Before(deadline); time.Sleep(guardPause) {
		if text, err := os.ReadFile(filepath.Join(directory+undone, guardError)); err == nil {
			return errors.Join(errors.New(string(text)), os.RemoveAll(directory+undone))
		}
		_, waiting := os.Stat(directory)
		_, working := os.Stat(directory + undone)
		if errors.Is(waiting, fs.ErrNotExist) && errors.Is(working, fs.ErrNotExist) {
			return nil
		}
	}
	return errors.New("the change is still being undone")
}
