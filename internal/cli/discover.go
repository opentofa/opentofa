// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/transport"
)

// discover writes the declarations of what some packages have on a host. It changes
// neither the host nor the state.
func discover(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("discover")
	sought := plan.Sought{}
	flags.Func("package", func(name string) error {
		if name == "" {
			return errors.New("a package has a name")
		}
		sought.Packages = append(sought.Packages, name)
		return nil
	})
	flags.BoolVar(&sought.Privileged, "privileged")
	out := flags.String("out")
	sshConfig := addSSHConfig(flags)
	const missing = "discover needs a host of the configuration, such as web1"
	from, code, ok := parseAfter(1, missing, flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if sought.Host = strings.TrimPrefix(flags.Arg(0), "host."); sought.Host == "" {
		return usageError(stderr, missing)
	}
	if len(sought.Packages) == 0 {
		return usageError(stderr, "discover needs the packages to look for, each one with -package")
	}
	from.sshConfig, from.out = *sshConfig, *out
	from, err := one(from)
	if err == nil {
		err = from.fill()
	}
	if err != nil {
		return failure(stderr, err)
	}
	return discoverIn(from, sought, stdout, stderr)
}

// discoverIn discovers a host of a configuration, or of a unit.
func discoverIn(from source, sought plan.Sought, stdout, stderr io.Writer) int {
	saved, _, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	// It does not wait for the lock: a state is replaced at once.
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	// The objects of the providers may tell how to reach the host.
	engine.Recall(recorded)
	engine.ReadRemoteStates(remoteOutputs)
	configuration, diags := from.load(engine)
	if diags.HasErrors() {
		return report(stderr, configuration, diags)
	}
	found, foundDiags := plan.Discover(configuration, saved, transport.Connector{SSHConfig: from.sshConfig}.Connect, sought)
	if code := report(stderr, configuration, append(diags, foundDiags...)); code != ExitOK {
		return code
	}
	for _, warning := range found.Warnings() {
		_, _ = fmt.Fprintln(stderr, warning)
	}
	if found.Empty() {
		return printTo(stderr, "There is nothing to declare.\n")
	}
	text := ""
	if from.out == "" {
		text = found.HCL()
	} else {
		source, err := sourceOf(from.dir, from.out)
		if err == nil {
			text, err = found.WriteModule(from.out, source)
		}
		if err != nil {
			return failure(stderr, err)
		}
		_, _ = fmt.Fprintf(stderr, "%s is written. The configuration calls it with this:\n", from.out)
	}
	if code := printTo(stdout, text); code != ExitOK {
		return code
	}
	return printTo(stderr, "Read the result before you keep it: a secret may be left in it.\n")
}

// sourceOf returns the path of a new directory from the one of a configuration, as
// the source of a module.
func sourceOf(dir, out string) (string, error) {
	parent, err := filepath.Abs(filepath.Dir(filepath.Clean(out)))
	if err == nil {
		parent, err = filepath.EvalSymlinks(parent)
	}
	if err != nil {
		return "", err
	}
	if dir, err = filepath.Abs(dir); err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return "", err
	}
	path, err := filepath.Rel(dir, filepath.Join(parent, filepath.Base(filepath.Clean(out))))
	if err != nil {
		return "", err
	}
	if path = filepath.ToSlash(path); !strings.HasPrefix(path, "../") {
		path = "./" + path
	}
	return path, nil
}
