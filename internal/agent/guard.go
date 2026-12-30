// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// renaming it decides, once, whether the change stays or is undone. When the
// machine restarts before, a unit of systemd undoes the change.
const (
	guardPrefix = "tofa-guard-"
	guardPlan   = "plan.json"
	guardReady  = "ready"
	guardNow    = "now"
	guardError  = "error"
	guardAgent  = "agent"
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

// Where the guards that outlive a restart are. The tests use other directories.
var (
	guardStore = "/var/lib/tofa/guards"
	guardUnits = "/etc/systemd/system"
	// guardMarks is emptied when the machine starts.
	guardMarks = "/run"
	// outlives tells whether something can start a guard again.
	outlives = func(root string) bool {
		_, err := os.Stat("/run/systemd/system")
		return err == nil && os.Geteuid() == 0 && root == "/"
	}
)

// guardUnit starts a guard again once the services that it may act on have
// started. What it has to do may wait for them: nothing waits for it.
const guardUnit = `[Unit]
Description=Undoes a change of tofa that was not confirmed before a restart
ConditionPathExists=!%[1]s
After=basic.target nftables.service tofa-nftables.service ssh.service sshd.service

[Service]
ExecStart=/bin/sh -c 'for d in %[2]s %[2]s` + undone + ` %[2]s` + confirmed + `; do test ! -x $d/` + guardAgent + ` || exec $d/` + guardAgent + ` --guard %[2]s --restarted; done'
`

// guards returns the directory of the guards that end with the machine.
func guards() string {
	if os.Geteuid() == 0 {
		return "/run"
	}
	return os.TempDir()
}

// unitOf returns the unit of a guard, what makes the machine start it, and what
// tells that the machine did not restart since.
func unitOf(directory string) (unit, wanted, mark string) {
	name := filepath.Base(directory)
	return filepath.Join(guardUnits, name+".service"), filepath.Join(guardUnits, "multi-user.target.wants", name+".service"), filepath.Join(guardMarks, name)
}

// arm makes the machine start a guard again after a restart. Its program is
// copied, as the one that runs is not kept.
func arm(directory string) error {
	program, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	defer func() { _ = program.Close() }()
	copied, err := os.OpenFile(filepath.Join(directory, guardAgent), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(copied, program)
	if err := errors.Join(err, copied.Close()); err != nil {
		return err
	}
	unit, wanted, mark := unitOf(directory)
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(unit, fmt.Appendf(nil, guardUnit, mark, directory), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(wanted), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(unit, wanted); err != nil {
		return err
	}
	// The change may cut the power too.
	syscall.Sync()
	return nil
}

// disarm forgets a guard whose directory was renamed, or that did not start.
func disarm(directory string) error {
	if filepath.Dir(directory) != guardStore {
		return nil
	}
	var errs []error
	unit, wanted, mark := unitOf(directory)
	for _, path := range []string{wanted, unit, mark} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// decide renames the directory of a guard. The error is fs.ErrNotExist when that
// was already done.
func decide(directory, suffix string) error {
	if err := os.Rename(directory, directory+suffix); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(directory))
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}

// startGuard starts a guard and returns its directory once it is ready.
func startGuard(root string, request Request) (_ *resource.Object, err error) {
	parent, program, lasts := guards(), "/proc/self/exe", outlives(root)
	if lasts {
		parent = guardStore
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
	}
	directory, err := os.MkdirTemp(parent, guardPrefix)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, disarm(directory), os.RemoveAll(directory))
		}
	}()
	plan, err := json.Marshal(guarded{Root: root, Seconds: request.Seconds, Undo: request.Undo})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(directory, guardPlan), plan, 0o600); err != nil {
		return nil, err
	}
	if lasts {
		if err := arm(directory); err != nil {
			return nil, err
		}
		program = filepath.Join(directory, guardAgent)
	}
	// The file of the program may already be removed. Its own session keeps
	// the guard alive when the connection ends.
	command := exec.Command(program, "--guard", directory)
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
	if err := decide(directory, undone); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return plan.undo(directory)
}

// Restarted ends the work of a guard after a restart of the machine: a change
// that was not confirmed before is undone.
func Restarted(directory string) error {
	if _, err := os.Stat(directory + confirmed); err == nil {
		return forget(directory, confirmed)
	}
	if err := decide(directory, undone); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// The machine may have restarted while the change was being undone.
	text, err := os.ReadFile(filepath.Join(directory+undone, guardPlan))
	if errors.Is(err, fs.ErrNotExist) {
		return disarm(directory)
	}
	if err != nil {
		return err
	}
	var plan guarded
	if err := json.Unmarshal(text, &plan); err != nil {
		return err
	}
	return plan.undo(directory)
}

// undo undoes the changes of a guard whose directory was renamed for that.
func (g *guarded) undo(directory string) error {
	var errs []error
	for _, request := range g.Undo {
		if _, err := Execute(g.Root, request); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	if err == nil {
		return forget(directory, undone)
	}
	// Only the error stays: another restart must not undo later changes.
	left := directory + undone
	errs = []error{err, disarm(directory)}
	for _, name := range []string{guardAgent, guardPlan, guardReady, guardNow} {
		errs = append(errs, os.RemoveAll(filepath.Join(left, name)))
	}
	return errors.Join(append(errs, os.WriteFile(filepath.Join(left, guardError), []byte(err.Error()), 0o600))...)
}

// forget removes what is left of a guard.
func forget(directory, suffix string) error {
	return errors.Join(disarm(directory), os.RemoveAll(directory+suffix))
}

func checkGuard(directory string) error {
	if parent := filepath.Dir(directory); parent != filepath.Clean(guards()) && parent != guardStore || !strings.HasPrefix(filepath.Base(directory), guardPrefix) || strings.Contains(filepath.Base(directory), ".") {
		return fmt.Errorf("%q is not a guard", directory)
	}
	return nil
}

// confirm keeps the change of a guard.
func confirm(directory string) error {
	if err := checkGuard(directory); err != nil {
		return err
	}
	if err := decide(directory, confirmed); errors.Is(err, fs.ErrNotExist) {
		return errors.New("it is too late to keep the change: it was undone")
	} else if err != nil {
		return err
	}
	return forget(directory, confirmed)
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
