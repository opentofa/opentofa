// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// parseState parses the arguments of a subcommand of state that takes some. The text tells
// what is missing without them.
func parseState(count int, missing string, flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	from = newSource(".")
	flags.StringVar(&from.unitName, "unit")
	code, ok = parseArguments(flags, args, count, count, missing, stderr)
	return from, code, ok
}

// parseAddresses parses the arguments of a command that takes any number of addresses.
func parseAddresses(flags *flagSet, args []string, stderr io.Writer) (from source, code int, ok bool) {
	from = newSource(".")
	flags.StringVar(&from.unitName, "unit")
	if code, ok = parse(flags, args, stderr); !ok {
		return from, code, false
	}
	if dir := directoryAmong(flags); dir != "" {
		return from, usageError(stderr, givenDirectory(flags, dir)), false
	}
	return from, ExitOK, true
}

// readFor reads the state of a subcommand that changes nothing.
func readFor(from source) (*state.State, error) {
	saved, err := storeOf(from)
	if err != nil {
		return nil, err
	}
	return saved.Read()
}

// named returns the addresses of what some names mean in a state, each one once. Each
// name must have a meaning.
func named(recorded *state.State, names []string) ([]string, error) {
	var found []string
	for _, name := range names {
		addresses := recorded.Named(name)
		if len(addresses) == 0 {
			return nil, fmt.Errorf("nothing in the state is %s or is on it", name)
		}
		found = append(found, addresses...)
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// listState lists the addresses of what is managed.
func listState(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state list")
	from, code, ok := parseAddresses(flags, args, stderr)
	if !ok {
		return code
	}
	recorded, err := readFor(from)
	if err != nil {
		return failure(stderr, err)
	}
	addresses := recorded.Addresses()
	if flags.NArg() > 0 {
		if addresses, err = named(recorded, flags.Args()); err != nil {
			return failure(stderr, err)
		}
	}
	for _, address := range addresses {
		if code := printTo(stdout, harmless(address)+"\n"); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// showManaged shows what the state has at one address.
func showManaged(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state show")
	asJSON := flags.Bool("json", false)
	address, from, code, ok := parseNamed(flags, args, "state show needs the address of what to show: tofa state list has them", stderr)
	if !ok {
		return code
	}
	recorded, err := readFor(from)
	if err != nil {
		return failure(stderr, err)
	}
	if !slices.Contains(recorded.Addresses(), address) {
		return failure(stderr, notManaged(recorded, address))
	}
	if !*asJSON {
		text, err := plan.ShowManaged(recorded, address)
		if err != nil {
			return failure(stderr, err)
		}
		return printTo(stdout, text)
	}
	if err := hide(recorded); err != nil {
		return failure(stderr, err)
	}
	if one := recorded.Resources[address]; one != nil {
		return printJSON(stdout, stderr, one)
	}
	return printJSON(stdout, stderr, recorded.Objects[address])
}

// notManaged tells that a state does not have an address, and which ones it could be.
func notManaged(recorded *state.State, address string) error {
	if list := recorded.Named(address); len(list) > 0 {
		return fmt.Errorf("%s names several things, choose one: %s", address, strings.Join(list, ", "))
	}
	return fmt.Errorf("nothing in the state is %s", address)
}

// editState changes a state that is locked, once a copy of it is kept. The function
// tells what it did. When it is only a trial, nothing is written.
func editState(from source, trial bool, stdout, stderr io.Writer, edit func(*state.Store, *state.State) (string, error)) int {
	from, err := one(from)
	if err != nil {
		return failure(stderr, err)
	}
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	unlock, err := lock(saved, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer unlock()
	former, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := former.Clone()
	if err != nil {
		return failure(stderr, err)
	}
	done, err := edit(saved, recorded)
	if errors.Is(err, errDeclined) {
		_ = printTo(stdout, "Nothing was changed.\n")
		return ExitError
	}
	if err != nil {
		return failure(stderr, err)
	}
	if trial {
		return printTo(stdout, done)
	}
	backup, err := saved.Backup(former)
	if err != nil {
		return failure(stderr, fmt.Errorf("the state is not changed, as no copy of it can be kept: %w", err))
	}
	_, _ = io.WriteString(stderr, paint(stderr, yellow, saved.Notice()))
	if err := saved.Write(recorded); err != nil {
		return failure(stderr, err)
	}
	// The contents stay until the next apply: the copy may be put back.
	if err := saved.Convert(); err != nil {
		return failure(stderr, err)
	}
	if code := printTo(stdout, done); code != ExitOK || backup == "" {
		return code
	}
	return printTo(stderr, "The former state is in "+fromStart(backup)+". To put it back: "+inDirectory("", "state push -force "+shellWord(backup))+"\n")
}

// errDeclined tells that a change was not confirmed.
var errDeclined = errors.New("not confirmed")

// removeState removes resources from the state without reaching any machine.
func removeState(args []string, stdout, stderr io.Writer) int {
	name, from, code, ok := parseNamed(newFlags("state rm"), args, "state rm needs the address of a resource, such as file.motd, or a host, such as host.web1", stderr)
	if !ok {
		return code
	}
	from, err := one(from)
	if err != nil {
		return failure(stderr, err)
	}
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	forgotten, err := forgetIn(saved, name, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	for _, address := range forgotten {
		if code := printTo(stdout, address+": forgotten, nothing else was changed\n"); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// forgetIn forgets a resource, or all those of a host, and returns their
// addresses.
func forgetIn(store *state.Store, name string, stderr io.Writer) (forgotten []string, err error) {
	unlock, err := lock(store, stderr)
	if err != nil {
		return nil, err
	}
	defer unlock()
	recorded, err := store.Read()
	if err != nil {
		return nil, err
	}
	for _, address := range slices.Sorted(maps.Keys(recorded.Resources)) {
		if name == address || name == "host."+recorded.Resources[address].Host {
			forgotten = append(forgotten, address)
			delete(recorded.Resources, address)
		}
	}
	if _, ok := recorded.Objects[name]; ok {
		forgotten = append(forgotten, name)
		delete(recorded.Objects, name)
	}
	if len(forgotten) == 0 {
		return nil, fmt.Errorf("nothing in the state is %s or is on it", name)
	}
	_, _ = io.WriteString(stderr, paint(stderr, yellow, store.Notice()))
	if err := store.Write(recorded); err != nil {
		return nil, err
	}
	return forgotten, store.Prune(recorded)
}

// pullState writes the whole state, as it is kept.
func pullState(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("state pull"), args, stderr)
	if !ok {
		return code
	}
	if len(from.inputs) > 0 {
		return usageError(stderr, "state pull has no -var: it needs no value")
	}
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	if recorded.Serial == 0 {
		return failure(stderr, errors.New("there is no state yet"))
	}
	if !saved.IsInClear() && isTerminal(plain(stdout)) {
		return failure(stderr, errors.New("the state is encrypted, and a terminal cannot show it: write it in a file, with tofa state pull >FILE. To see what is managed, run tofa show"))
	}
	text, err := saved.Export(recorded)
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text))
}

func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// pushState replaces the whole state by the one of a file.
func pushState(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("state push")
	force := flags.Bool("force", false)
	path, from, code, ok := parseNamed(flags, args, "state push needs the file of a state. To send the one that a former command could not send, run tofa push", stderr)
	if !ok {
		return code
	}
	var text []byte
	var err error
	if path == standardInput {
		path = standardInputName
		text, err = io.ReadAll(stdin)
	} else {
		text, err = os.ReadFile(path)
	}
	if err != nil {
		return failure(stderr, err)
	}
	return editState(from, false, stdout, stderr, func(saved *state.Store, recorded *state.State) (string, error) {
		next, err := saved.Parse(path, text)
		if err == nil {
			err = recorded.CanBecome(next)
		}
		if err != nil && (!*force || next == nil) {
			if next != nil {
				err = fmt.Errorf("%w. Nothing was changed. To replace it all the same: tofa state push -force", err)
			}
			return "", err
		}
		recorded.Become(next)
		return "The state is replaced: it now manages " + fmt.Sprint(countOf(recorded)) + " resources.\n", nil
	})
}
