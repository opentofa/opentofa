// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/state"
)

// savePlan puts a plan in a file, and tells how to apply it.
func savePlan(changes *plan.Plan, home, sum string, locks registry.Locks, path string, stdout, stderr io.Writer) error {
	key, err := keyFile()
	if err != nil {
		return err
	}
	saved, err := changes.Save(home, sum, locks)
	if err != nil {
		return err
	}
	created, err := saved.Write(path, key)
	if created {
		newKey(stderr, key)
	}
	if err != nil {
		return err
	}
	how := "encrypted"
	if saved.Clear {
		how = "in clear as the state is: whoever can read the file reads its secrets"
	}
	_, err = fmt.Fprintf(stdout, "The plan is saved, %s. Apply it with: %s\n", how, inDirectory("", "apply "+shellWord(path)))
	return err
}

func readPlan(path string) (*plan.Saved, string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, "", err
	}
	saved, err := plan.ReadSaved(path, key)
	return saved, key, err
}

// readTrustedPlan reads a plan to do what it says. Only the owners of the key can
// write an encrypted one. Anyone can write one in clear: it is refused unless its
// configuration keeps its state in clear.
func readTrustedPlan(path string) (*plan.Saved, string, error) {
	saved, key, err := readPlan(path)
	if err != nil || saved.Sealed {
		return saved, key, err
	}
	inClear, err := keepsInClear(saved)
	if err == nil && !inClear {
		err = fmt.Errorf("%s is not encrypted, and its configuration, in %s, does not have encrypted = false: anyone may have written it. Make the plan again", path, saved.Configuration.Dir)
	}
	return saved, key, err
}

// keepsInClear tells whether the configuration of a plan, or its stack, keeps the
// state in clear now.
func keepsInClear(saved *plan.Saved) (bool, error) {
	dir := saved.Configuration.Dir
	if configuration, _ := state.WorkspaceAt(saved.Home); filepath.Clean(configuration) == filepath.Clean(dir) {
		from := newSource(dir)
		from.isBase = true
		at, err := placeOf(from)
		return at.inClear, err
	}
	// The home of a unit is .tofa/units/NAME, next to its stack.
	stack, diags := config.ReadStack(filepath.Dir(filepath.Dir(filepath.Dir(saved.Home))))
	if diags.HasErrors() {
		return false, &configurationError{Diagnostics: diags, files: stack.Files}
	}
	return stack != nil && stack.Clear, nil
}

// applySaved makes the changes of the plan of a file, which was read before: it
// asks nothing.
func applySaved(from source, path string, wave int, stdout, stderr io.Writer) int {
	planned, key, err := readTrustedPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	if err := isHere(planned); err != nil {
		return failure(stderr, err)
	}
	from.saved, from.dir, from.options = planned, planned.Configuration.Dir, planned.Options
	store, err := place{planned.Home, planned.Bucket, planned.Clear}.open(key)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, store, key) }()
	command := "apply"
	if from.options.Destroy {
		command = "destroy"
	}
	return changeIn(store, command, from.options.Plan, from, wave, func() bool { return true }, stdout, stderr)
}

// isHere refuses a plan whose configuration is not on this computer.
func isHere(planned *plan.Saved) error {
	dir := planned.Configuration.Dir
	if !isDirectory(dir) {
		return fmt.Errorf("the plan is the one of the directory %s, which is not here: apply it from where it was made", dir)
	}
	if files, err := filepath.Glob(filepath.Join(dir, "*"+config.Extension)); err == nil && len(files) == 0 {
		// A state would be made there.
		return fmt.Errorf("there is no configuration here: apply the plan from the directory where it was made, with tofa -chdir=DIR apply")
	}
	return nil
}

// show shows the plan of a file or the state, without reaching anything.
func show(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("show")
	asJSON := flags.Bool("json", false)
	from := newSource(".")
	flags.StringVar(&from.unitName, "unit")
	if code, ok := parseArguments(flags, args, 0, 1, "", stderr); !ok {
		return code
	}
	path := flags.Arg(0)
	switch {
	case flags.NArg() == 0:
		return showCurrent(from, *asJSON, stdout, stderr)
	case isDirectory(path):
		return usageError(stderr, givenDirectory(flags, path))
	}
	if from.unitName != "" {
		return usageError(stderr, "a saved plan is already the one of a unit: show takes no -unit with it")
	}
	saved, _, err := readPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	if *asJSON {
		return printTo(stdout, string(saved.JSON)+"\n")
	}
	return printTo(stdout, paintPlan(stdout, saved.Text))
}
