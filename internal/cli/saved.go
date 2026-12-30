// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// writer is a plan that a file can hold: the one of a configuration, or of a stack.
type writer interface {
	Write(path, keyFile string) (keyCreated bool, err error)
}

// savePlan puts a plan in a file, and tells how to apply it.
func savePlan(saved writer, inClear bool, path string, stdout, stderr io.Writer) error {
	key, err := keyFile()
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
	if inClear {
		how = "in clear as the state is: whoever can read the file reads its secrets"
	}
	_, err = fmt.Fprintf(stdout, "The plan is saved, %s. Apply it with: %s\n", how, inDirectory("", "apply "+shellWord(path)))
	return err
}

// readPlan reads the plan of a configuration, or the one of a stack: the other one is
// nil.
func readPlan(path string) (*plan.Saved, *plan.SavedStack, string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, nil, "", err
	}
	saved, stack, err := plan.ReadSaved(path, key)
	return saved, stack, key, err
}

// readTrustedPlan reads a plan to do what it says. Only the owners of the key can
// write an encrypted one. Anyone can write one in clear, with the directory that
// it wants: it is refused unless it is the plan of the working directory, whose
// configuration keeps its state in clear.
func readTrustedPlan(path string) (*plan.Saved, *plan.SavedStack, string, error) {
	saved, stack, key, err := readPlan(path)
	if err != nil || saved != nil && saved.Sealed || stack != nil && stack.Sealed {
		return saved, stack, key, err
	}
	refuse := func(inClear bool, err error, dir string) error {
		if err == nil && !inClear {
			err = fmt.Errorf("%s is not encrypted, and its configuration, in %s, does not have encrypted = false: anyone may have written it. Make the plan again", path, dir)
		}
		return err
	}
	if saved != nil {
		inClear, err := keepsInClear(saved)
		return saved, nil, key, refuse(inClear, err, saved.Configuration.Dir)
	}
	for _, unit := range stack.Units {
		home, _ := unit.Place()
		inClear, err := stackKeepsInClear(home)
		if err := refuse(inClear, err, stackOfHome(home)); err != nil {
			return nil, nil, key, err
		}
	}
	return nil, stack, key, nil
}

// keepsInClear tells whether the configuration of a plan, or its stack, keeps the
// state in clear now. The plan names this directory itself: it only counts when it
// is the working directory, which the plan did not choose.
func keepsInClear(saved *plan.Saved) (bool, error) {
	if dir := saved.Configuration.Dir; !ofStack(saved) {
		if err := isWorkingDirectory(dir); err != nil {
			return false, err
		}
		from := newSource(dir)
		from.isBase = true
		at, err := placeOf(from)
		return at.inClear, err
	}
	return stackKeepsInClear(saved.Home)
}

// ofStack tells whether a plan is the one of a unit of a stack.
func ofStack(saved *plan.Saved) bool {
	configuration, _ := state.WorkspaceAt(saved.Home)
	return filepath.Clean(configuration) != filepath.Clean(saved.Configuration.Dir)
}

// stackOfHome returns the directory of the stack of a unit, whose home is
// .tofa/units/NAME next to it.
func stackOfHome(home string) string { return filepath.Dir(filepath.Dir(filepath.Dir(home))) }

func stackKeepsInClear(home string) (bool, error) {
	if err := isWorkingDirectory(stackOfHome(home)); err != nil {
		return false, err
	}
	stack, diags := config.ReadStack(stackOfHome(home))
	if diags.HasErrors() {
		return false, &configurationError{Diagnostics: diags, files: stack.Files}
	}
	return stack != nil && stack.Clear, nil
}

// isWorkingDirectory refuses a plan in clear whose directory is not the working
// directory.
func isWorkingDirectory(dir string) error {
	here, err := os.Getwd()
	if err == nil {
		here, err = filepath.EvalSymlinks(here)
	}
	if err != nil {
		return err
	}
	there, err := filepath.Abs(dir)
	if err == nil {
		there, err = filepath.EvalSymlinks(there)
	}
	if err != nil || there != here {
		advice := "tofa -chdir=" + harmless(dir)
		return fmt.Errorf("the plan is not encrypted: anyone may have written it, with the directory that it names, %s. It is only applied from this directory: %s", harmless(dir), advice)
	}
	return nil
}

// applySaved makes the changes of the plan of a file, which was read before: it
// asks nothing.
func applySaved(from source, path string, stdout, stderr io.Writer) int {
	planned, stack, key, err := readTrustedPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	if stack != nil {
		return applySavedStack(from, stack, key, stdout, stderr)
	}
	if from.options.Wave > 0 && planned.Options.Wave > 0 {
		return usageError(stderr, hasWaves)
	}
	if err := isHere(planned); err != nil {
		return failure(stderr, err)
	}
	return applyPlan(from, planned, key, stdout, stderr)
}

// hasWaves refuses other waves than those that a plan was shown with.
const hasWaves = "this saved plan already has its waves: apply takes no -wave with it"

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

// applyPlan makes the changes of the plan of a configuration, or of a unit.
func applyPlan(from source, planned *plan.Saved, key string, stdout, stderr io.Writer) int {
	given := from.options
	from.saved, from.dir, from.options = planned, planned.Configuration.Dir, planned.Options
	if from.options.Wave == 0 {
		from.options.Wave, from.options.MaxFailures = given.Wave, given.MaxFailures
	}
	store, err := place{planned.Home, planned.Bucket, planned.Clear}.open(key)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, store, key) }()
	command := "apply"
	if from.options.Destroy {
		command = "destroy"
	}
	return changeIn(store, command, from.options.Plan, from, func() bool { return true }, stdout, stderr)
}

// show shows the plan of a file or the state, without reaching anything.
func show(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("show")
	asJSON, ofState, ofConfiguration := flags.Bool("json", false), flags.Bool("state", false), flags.Bool("config", false)
	planned, module := flags.String("plan"), flags.String("module")
	from := newSource(".")
	flags.StringVar(&from.unitName, "unit")
	if code, ok := parseArguments(flags, args, 0, 1, "", stderr); !ok {
		return code
	}
	path := flags.Arg(0)
	asked := flags.NArg()
	for _, name := range []string{"state", "config", "plan", "module"} {
		if flags.isGiven(name) {
			asked++
		}
	}
	switch {
	case asked > 1:
		return usageError(stderr, "show takes one of -state, -plan, -config, -module and a saved plan")
	case *ofConfiguration || *module != "":
		if !*asJSON {
			return usageError(stderr, "-config and -module write what the files declare for a program: add -json")
		}
		if from.unitName != "" {
			return usageError(stderr, "to show the configuration of a unit, name the directory of its source with -module")
		}
		if *module != "" {
			from.dir = *module
		}
		return describeConfiguration(from.dir, stdout, stderr)
	case path != "" && isDirectory(path):
		return usageError(stderr, givenDirectory(flags, path))
	case path == "":
		path = *planned
	}
	_ = *ofState // It is what is shown without any of them.
	if path == "" {
		return writeDocument(*asJSON, stdout, stderr, func(asJSON bool, stdout io.Writer) int {
			return showCurrent(from, asJSON, viewOf(stderr).sensitive, stdout, stderr)
		})
	}
	if from.unitName != "" {
		return usageError(stderr, "a saved plan is shown as a whole: show takes no -unit with it")
	}
	if viewOf(stderr).sensitive {
		return usageError(stderr, "a saved plan is kept as a text without its sensitive values: only tofa plan -show-sensitive shows them")
	}
	saved, stack, _, err := readPlan(path)
	if err != nil {
		return failure(stderr, err)
	}
	return writeDocument(*asJSON, stdout, stderr, func(asJSON bool, stdout io.Writer) int {
		switch {
		case stack != nil:
			return showSavedStack(stack, asJSON, stdout, stderr)
		case asJSON:
			return printTo(stdout, string(saved.JSON)+"\n")
		}
		// Anyone can write a plan in clear: its text does not drive the terminal.
		return printTo(stdout, paintPlan(stdout, harmless(saved.Text)))
	})
}
