// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// testTimeout is how long a command that only looks at the machine can last.
const testTimeout = 30 * time.Second

// Shell is something that a command does once. What tells that it is done is
// another command.
type Shell struct{}

// Key returns the attribute that identifies a command: what it does is done
// when this other one succeeds.
func (Shell) Key() string { return "unless" }

// Arguments returns the arguments of a command.
func (Shell) Arguments() map[string]Argument {
	command := func(value string) string {
		if value == "" {
			return "The command is empty."
		}
		return ""
	}
	return map[string]Argument{
		"create":  {Required: true, Option: true, Check: command},
		"creates": {Check: checkPath, OneOf: "unless", Attributes: []string{"unless"}},
		"unless":  {Check: command, OneOf: "creates"},
		"delete":  {Option: true, Check: command},
	}
}

// Object returns the command that the arguments describe.
func (Shell) Object(arguments map[string]string) *Object {
	test := arguments["unless"]
	if path := arguments["creates"]; path != "" {
		test = "test -e " + quote(path)
	}
	return &Object{Attributes: map[string]string{"unless": test}, Options: copySet(arguments, map[string]string{}, "create", "delete")}
}

// unanswered is the exit code of a command that cannot tell whether something is
// done: the one of a temporary failure in sysexits.h.
const unanswered = 75

// Unanswered reports that the machine cannot tell for now whether an object is
// there.
type Unanswered struct{ Reason string }

func (u *Unanswered) Error() string { return "cannot tell whether it is done: " + u.Reason }

// Read returns the command when it is already done, nil otherwise. The error is
// an *Unanswered when the machine cannot tell.
func (Shell) Read(root, test string) (*Object, error) {
	if err := succeeds(root, test); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && (exit.ExitCode() == unanswered || !exit.Exited()) {
			return nil, &Unanswered{err.Error()}
		}
		return nil, notRun(err)
	}
	return &Object{Attributes: map[string]string{"unless": test}}, nil
}

// succeeds runs a command that changes nothing.
func succeeds(root, command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	_, err := outputContext(ctx, root, "sh", "-c", command)
	if ctx.Err() != nil {
		return &Unanswered{fmt.Sprintf("the command lasted more than %s: %s", testTimeout, command)}
	}
	return err
}

// notRun returns the error of a command that could not run, and not the one of
// a command that failed.
func notRun(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	return err
}

// Write runs the command.
func (Shell) Write(root string, object *Object) error {
	_, err := output(root, "sh", "-c", object.Options["create"])
	return err
}

// Removable tells that what was already done is not undone.
func (Shell) Removable(adopted bool) bool { return !adopted }

// CanDelete tells whether there is a command that undoes it.
func (Shell) CanDelete(options map[string]string) bool { return options["delete"] != "" }

// DeleteWith runs the command that undoes it.
func (Shell) DeleteWith(root, _ string, options map[string]string) error {
	_, err := output(root, "sh", "-c", options["delete"])
	return err
}

// Delete is not possible without its options.
func (Shell) Delete(string, string) error { return errors.New("no command tells how to undo this one") }
