// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
)

const (
	// workspaceFile has the name of the workspace that was selected, next to the state.
	workspaceFile = "workspace"
	// deletedDirectory has the last states of the workspaces that were deleted.
	deletedDirectory = "deleted"
)

var errStackWorkspace = errors.New("a stack has no workspaces: its units already have a state each. Use another stack, or unset TOFA_WORKSPACE")

// workspaceOf returns the workspace of the configuration of a directory that the
// commands work on: the one of the environment, or else the one that was selected.
func workspaceOf(dir string) (string, error) {
	name := os.Getenv("TOFA_WORKSPACE")
	if name == "" {
		text, err := os.ReadFile(filepath.Join(dir, state.Directory, workspaceFile))
		if errors.Is(err, fs.ErrNotExist) {
			return state.DefaultWorkspace, nil
		}
		if err != nil {
			return "", err
		}
		name = strings.TrimSpace(string(text))
	}
	if !state.IsWorkspace(name) {
		return "", errWorkspaceName(name)
	}
	return name, nil
}

func errWorkspaceName(name string) error {
	return fmt.Errorf("%q is not the name of a workspace: it has letters, digits, dots, dashes and underscores, and starts with a letter or a digit", name)
}

// noWorkspaceError tells that no workspace has a name. Any other error may hide one.
type noWorkspaceError struct{ name string }

func (e *noWorkspaceError) Error() string {
	return fmt.Sprintf("there is no workspace %[1]s: tofa workspace list shows them, and tofa workspace new %[1]s creates it", e.name)
}

// in returns the place of a workspace of the configuration that is at this place. The
// workspace must exist: a mistake in its name would create everything twice.
func (p place) in(name string) (place, error) {
	if name == state.DefaultWorkspace {
		return p, nil
	}
	inside := place{state.WorkspaceHome(p.home, name), p.bucket.Workspace(name), p.inClear}
	if _, err := os.Stat(inside.home); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return inside, err
	}
	names, err := p.workspaces()
	if err == nil && !slices.Contains(names, name) {
		err = &noWorkspaceError{name}
	}
	return inside, err
}

func (p place) workspaces() ([]string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, err
	}
	return state.Workspaces(p.home, key, p.bucket)
}

// base returns the place of the default workspace of a configuration.
func base(from source) (place, error) {
	if stack, diags := config.ReadStack(from.dir); diags.HasErrors() {
		return place{}, &configurationError{Diagnostics: diags, files: stack.Files}
	} else if stack != nil {
		return place{}, errStackWorkspace
	}
	from.isBase = true
	return placeOf(from)
}

// tellWorkspace tells which workspace a command works on, unless it is the default one.
func tellWorkspace(saved *state.Store, stderr io.Writer) {
	if _, name := state.WorkspaceAt(saved.Home()); name != state.DefaultWorkspace {
		_, _ = fmt.Fprintf(stderr, "Workspace: %s.\n", name)
	}
}

// parseWorkspace parses the arguments of a subcommand of workspace: a name if it wants
// one.
func parseWorkspace(flags *flagSet, args []string, named bool, stderr io.Writer) (name string, at place, code int, ok bool) {
	count := 0
	if named {
		count = 1
	}
	if code, ok := parseArguments(flags, args, count, count, flags.name+" needs the name of a workspace", stderr); !ok {
		return "", at, code, false
	}
	if name = flags.Arg(0); named && !state.IsWorkspace(name) {
		return "", at, usageError(stderr, errWorkspaceName(name).Error()), false
	}
	at, err := base(newSource("."))
	if err != nil {
		return "", at, failure(stderr, err), false
	}
	return name, at, ExitOK, true
}

func listWorkspaces(args []string, stdout, stderr io.Writer) int {
	_, at, code, ok := parseWorkspace(newFlags("workspace list"), args, false, stderr)
	if !ok {
		return code
	}
	current, err := workspaceOf(at.home)
	if err != nil {
		return failure(stderr, err)
	}
	names, err := at.workspaces()
	if err != nil {
		return failure(stderr, err)
	}
	text := ""
	for _, name := range names {
		mark := "  "
		if name == current {
			mark = "* "
		}
		text += mark + name + "\n"
	}
	tell(stdout, "info", "Workspaces", lineWorkspaces, map[string]any{"workspaces": names, "current_workspace": current})
	return printTo(quiet(stdout), text)
}

func showWorkspace(args []string, stdout, stderr io.Writer) int {
	_, at, code, ok := parseWorkspace(newFlags("workspace show"), args, false, stderr)
	if !ok {
		return code
	}
	name, err := workspaceOf(at.home)
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, name+"\n")
}

// newWorkspace creates a workspace, whose state starts empty, and selects it.
func newWorkspace(args []string, stdout, stderr io.Writer) int {
	name, at, code, ok := parseWorkspace(newFlags("workspace new"), args, true, stderr)
	if !ok {
		return code
	}
	names, err := at.workspaces()
	if err == nil && slices.Contains(names, name) {
		err = fmt.Errorf("the workspace %s already exists: tofa workspace select %s", name, name)
	}
	if err != nil {
		return failure(stderr, err)
	}
	return createWorkspace(at, name, stdout, stderr)
}

func createWorkspace(at place, name string, stdout, stderr io.Writer) int {
	if err := selectIn(at, name); err != nil {
		return failure(stderr, err)
	}
	if code := printTo(stdout, "The workspace "+name+" is created and selected. Its state is empty.\n"); code != ExitOK {
		return code
	}
	_, _ = fmt.Fprintf(stderr, "%s it has the same hosts and the same resources as the others, unless the values of the variables change them: two workspaces must not manage the same thing.\n", paint(stderr, yellow, "Warning:"))
	return warnEnvironment(name, stderr)
}

func selectWorkspace(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("workspace select")
	orCreate := flags.Bool("or-create", false)
	name, at, code, ok := parseWorkspace(flags, args, true, stderr)
	if !ok {
		return code
	}
	_, err := at.in(name)
	if missing := new(noWorkspaceError); *orCreate && errors.As(err, &missing) {
		return createWorkspace(at, name, stdout, stderr)
	}
	if err == nil {
		err = selectIn(at, name)
	}
	if err != nil {
		return failure(stderr, err)
	}
	if code := printTo(stdout, "The workspace "+name+" is selected.\n"); code != ExitOK {
		return code
	}
	return warnEnvironment(name, stderr)
}

// warnEnvironment tells that the environment still names another workspace.
func warnEnvironment(name string, stderr io.Writer) int {
	if given := os.Getenv("TOFA_WORKSPACE"); given != "" && given != name {
		return printTo(stderr, paint(stderr, yellow, "Warning:")+" TOFA_WORKSPACE names another workspace, which the commands use while it is set.\n")
	}
	return ExitOK
}

// selectIn has the next commands work on a workspace, which this computer then knows.
func selectIn(at place, name string) error {
	path := filepath.Join(at.home, state.Directory, workspaceFile)
	if name == state.DefaultWorkspace {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(state.WorkspaceHome(at.home, name), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(name+"\n"), 0o600)
}

// deleteWorkspace deletes a workspace and its state, but nothing of what it manages.
func deleteWorkspace(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("workspace delete")
	force := flags.Bool("force", false)
	name, at, code, ok := parseWorkspace(flags, args, true, stderr)
	if !ok {
		return code
	}
	copied, err := dropWorkspace(at, name, *force, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	if copied != "" {
		_ = printTo(stderr, "Its last state is in "+fromStart(copied)+".\n")
	}
	return printTo(stdout, "The workspace "+name+" is deleted.\n")
}

func dropWorkspace(at place, name string, force bool, stderr io.Writer) (copied string, err error) {
	current, err := workspaceOf(at.home)
	switch {
	case err != nil:
		return "", err
	case name == state.DefaultWorkspace:
		return "", errors.New("the default workspace cannot be deleted")
	case name == current:
		return "", fmt.Errorf("%s is the workspace that the commands work on: select another one first", name)
	}
	inside, err := at.in(name)
	if err != nil {
		return "", err
	}
	key, err := keyFile()
	if err != nil {
		return "", err
	}
	saved, err := inside.open(key)
	if err != nil {
		return "", err
	}
	unlock, err := lock(saved, stderr)
	if err != nil {
		return "", err
	}
	defer unlock()
	recorded, err := saved.Read()
	if err != nil {
		return "", err
	}
	if count := countOf(recorded); count > 0 && !force {
		return "", fmt.Errorf("the workspace %s still manages %d resources: select it and run tofa destroy, or give -force to leave them as they are, managed by nothing", name, count)
	}
	if copied, err = saved.Backup(recorded); err != nil {
		return "", err
	}
	if copied != "" {
		kept := filepath.Join(at.home, state.Directory, deletedDirectory, name+"-"+filepath.Base(copied))
		if err := errors.Join(os.MkdirAll(filepath.Dir(kept), 0o700), os.Rename(copied, kept)); err != nil {
			return "", err
		}
		copied = kept
	}
	if err := saved.Drop(); err != nil {
		return copied, err
	}
	return copied, os.RemoveAll(inside.home)
}
