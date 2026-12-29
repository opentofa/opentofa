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
)

// savePlan puts a plan in a file, and tells how to apply it.
func savePlan(changes *plan.Plan, from source, sum string, locks registry.Locks, path string, stdout, stderr io.Writer) error {
	key, err := keyFile()
	if err != nil {
		return err
	}
	home := from.home
	if home == "" {
		home = from.dir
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
	_, err = fmt.Fprintf(stdout, "The plan is saved, encrypted. Apply it with: %s\n", inDirectory("", "apply "+shellWord(path)))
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

// applySaved makes the changes of the plan of a file, which was read before: it
// asks nothing.
func applySaved(from source, path string, wave int, stdout, stderr io.Writer) int {
	planned, key, err := readPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	if err := isHere(planned); err != nil {
		return failure(stderr, err)
	}
	from.saved, from.dir = planned, planned.Configuration.Dir
	store, err := place{planned.Home, planned.Bucket, planned.Clear}.open(key)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, store, key) }()
	return changeIn(store, "apply", plan.New, from, wave, func() bool { return true }, stdout, stderr)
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
	if code, ok := parseArguments(flags, args, 0, 1, "", stdout, stderr); !ok {
		return code
	}
	path := flags.Arg(0)
	switch {
	case flags.NArg() == 0 && !*asJSON:
		return usageError(stderr, "show needs the file of a saved plan, or -json to show the state")
	case flags.NArg() == 0:
		return showState(from, stdout, stderr)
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
	return printTo(stdout, saved.Text)
}
