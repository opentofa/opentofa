// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// taint makes the next apply replace an object.
func taint(args []string, stdout, stderr io.Writer) int { return mark("taint", args, stdout, stderr) }

// untaint takes it back.
func untaint(args []string, stdout, stderr io.Writer) int {
	return mark("untaint", args, stdout, stderr)
}

func mark(command string, args []string, stdout, stderr io.Writer) int {
	flags := newFlags(command)
	allowsMissing := flags.Bool("allow-missing", false)
	address, from, code, ok := parseNamed(flags, args, command+" needs the address of an object: tofa state list has them", stderr)
	if !ok {
		return code
	}
	if *allowsMissing {
		recorded, err := readFor(from)
		if err != nil {
			return failure(stderr, err)
		}
		if len(recorded.Named(address)) == 0 && !slices.Contains(recorded.Addresses(), address) {
			return report(stderr, &config.Config{}, hcl.Diagnostics{{Severity: hcl.DiagWarning, Summary: "Nothing to mark", Detail: notManaged(recorded, address).Error() + ", and -allow-missing was given."}})
		}
	}
	return editState(from, command, false, stdout, stderr, func(_ *state.Store, recorded *state.State) (string, error) {
		resource, object := recorded.Resources[address], recorded.Objects[address]
		switch {
		case recorded.Actions[address] != nil || strings.HasPrefix(address, "action."):
			return "", errors.New("an action has no object to replace. To do it again: tofa run " + address)
		case resource == nil && object == nil:
			return "", notManaged(recorded, address)
		case command == "untaint":
			switch {
			case resource != nil && resource.Tainted:
				resource.Tainted = false
			case object != nil && (object.Tainted || object.Unfinished):
				object.Tainted, object.Unfinished = false, false
			default:
				return "", fmt.Errorf("%s is not tainted", address)
			}
			return address + ": no longer tainted, nothing else was changed\n", nil
		case resource != nil:
			if resource.Tainted {
				return "", fmt.Errorf("%s is already tainted", address)
			}
			if err := plan.CanReplace(resource); err != nil {
				return "", fmt.Errorf("%s: %w", address, err)
			}
			resource.Tainted = true
		case object.Tainted || object.Unfinished:
			return "", fmt.Errorf("%s is already tainted", address)
		default:
			object.Tainted = true
		}
		return address + ": tainted, the next apply replaces it\n", nil
	})
}
