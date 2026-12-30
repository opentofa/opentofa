// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	id := flags.String("id")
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
	if flags.isGiven("id") {
		addresses = slices.DeleteFunc(addresses, func(address string) bool { return idOf(recorded, address) != *id })
	}
	for _, address := range addresses {
		tell(stdout, "info", harmless(address), lineAddress, nil)
		if code := printTo(quiet(stdout), harmless(address)+"\n"); code != ExitOK {
			return code
		}
	}
	return ExitOK
}

// idOf returns the attribute id of something that is managed, empty when it has none.
func idOf(recorded *state.State, address string) string {
	if one := recorded.Resources[address]; one != nil {
		return one.Attributes["id"]
	}
	var value struct {
		ID any `json:"id"`
	}
	if one := recorded.Objects[address]; one == nil || json.Unmarshal(one.Value, &value) != nil || value.ID == nil {
		return ""
	}
	return fmt.Sprint(value.ID)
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
	reveals := viewOf(stderr).sensitive
	return writeDocument(*asJSON, stdout, stderr, func(asJSON bool, stdout io.Writer) int {
		if !asJSON {
			text, err := plan.ShowManaged(recorded, address, reveals)
			if err != nil {
				return failure(stderr, err)
			}
			return printTo(stdout, text)
		}
		shown, err := recorded.Clone()
		if err == nil {
			err = hide(shown, reveals)
		}
		if err != nil {
			return failure(stderr, err)
		}
		if one := shown.Resources[address]; one != nil {
			return printJSON(stdout, stderr, one)
		}
		return printJSON(stdout, stderr, shown.Objects[address])
	})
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
func editState(from source, command string, trial bool, stdout, stderr io.Writer, edit func(*state.Store, *state.State) (string, error)) int {
	from, err := one(from)
	if err != nil {
		return failure(stderr, err)
	}
	entry, err := from.entry(command)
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
	backup, err := backUp(saved, former)
	if err != nil {
		return failure(stderr, err)
	}
	if entry.Changes, err = former.Edited(recorded); err != nil {
		return failure(stderr, err)
	}
	saved.Describe(entry)
	_, _ = io.WriteString(stderr, paint(stderr, yellow, saved.Notice()))
	if err = saved.Write(recorded); err == nil {
		// The contents stay until the next apply: the copy may be put back.
		err = saved.Convert()
	}
	result := resultOf(err)
	for i := range entry.Changes {
		entry.Changes[i].Result = result
	}
	if err := errors.Join(err, saved.End(result, entry.Changes)); err != nil {
		return failure(stderr, err)
	}
	if code := printTo(stdout, done); code != ExitOK {
		return code
	}
	return printTo(stderr, backup)
}

// backUp keeps a copy of a state that is about to change, and tells how to put it back.
func backUp(saved *state.Store, former *state.State) (told string, err error) {
	path, err := saved.Backup(former)
	if err != nil {
		return "", fmt.Errorf("the state is not changed, as no copy of it can be kept: %w", err)
	}
	if path == "" {
		return "", nil
	}
	return "The former state is in " + fromStart(path) + ". To put it back: " + inDirectory("", "state push -force "+shellWord(path)) + "\n", nil
}

// errDeclined tells that a change was not confirmed.
var errDeclined = errors.New("not confirmed")

// moveState gives another address to what the state has.
func moveState(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state mv")
	trial := flags.Bool("dry-run", false)
	from, code, ok := parseState(2, "state mv needs the address of what to move, then its new one", flags, args, stderr)
	if !ok {
		return code
	}
	return editState(from, "state mv", *trial, stdout, stderr, func(_ *state.Store, recorded *state.State) (string, error) {
		moves, err := recorded.Move(flags.Arg(0), flags.Arg(1))
		text := ""
		for _, one := range moves {
			text += fmt.Sprintf("%s -> %s: %s\n", one.From, one.To, did(*trial, "moved, nothing else was changed", "would be moved"))
		}
		return text, err
	})
}

func did(trial bool, done, would string) string {
	if trial {
		return would
	}
	return done
}

// removeState stops managing what some names mean, without reaching any machine.
func removeState(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("state rm")
	trial := flags.Bool("dry-run", false)
	from, code, ok := parseAddresses(flags, args, stderr)
	if !ok {
		return code
	}
	if flags.NArg() == 0 {
		return usageError(stderr, "state rm needs the addresses of what to stop managing")
	}
	return editState(from, "state rm", *trial, stdout, stderr, func(_ *state.Store, recorded *state.State) (string, error) {
		// The next apply starts with these machines, even without any resource left.
		var hosts, names []string
		for _, name := range flags.Args() {
			host, ok := strings.CutPrefix(name, "host.")
			unfinished := ok && recorded.UnfinishedHosts[host]
			if unfinished && !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
			if !unfinished || len(recorded.Named(name)) > 0 {
				names = append(names, name)
			}
		}
		addresses, err := named(recorded, names)
		if err != nil {
			return "", err
		}
		text := ""
		for _, address := range addresses {
			delete(recorded.Resources, address)
			delete(recorded.Objects, address)
			text += address + ": " + did(*trial, "forgotten, nothing else was changed", "would be forgotten") + "\n"
		}
		for _, host := range hosts {
			delete(recorded.UnfinishedHosts, host)
			text += "host." + host + ": the next apply " + did(*trial, "no longer starts", "would no longer start") + " with it\n"
		}
		return text, nil
	})
}

// replaceProvider gives the objects of a provider to another one.
func replaceProvider(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("state replace-provider")
	confirmed := addApprove(flags)
	from, code, ok := parseState(2, "state replace-provider needs the name of a provider, then the one that replaces it", flags, args, stderr)
	if !ok {
		return code
	}
	former, next := flags.Arg(0), flags.Arg(1)
	if strings.Contains(former+next, "/") {
		return usageError(stderr, "the state has the names that the configuration gives to the providers, such as random, and not their addresses. To change an address, change it in the providers block: the state stays as it is")
	}
	return editState(from, "state replace-provider", false, stdout, stderr, func(_ *state.Store, recorded *state.State) (string, error) {
		text := ""
		for _, address := range recorded.Addresses() {
			if one := recorded.Objects[address]; one != nil && one.Provider == former {
				one.Provider = next
				text += address + "\n"
			}
		}
		if text == "" {
			return "", fmt.Errorf("the state has no object of the provider %s", former)
		}
		if !*confirmed {
			_ = printTo(stdout, fmt.Sprintf("The provider %s will manage these objects of %s:\n%s", next, former, text))
			if !confirm(stdin, stdout, "Type yes to change the state:") {
				return "", errDeclined
			}
		}
		return fmt.Sprintf("The provider %s now manages the objects of %s: %d.\n", next, former, strings.Count(text, "\n")), nil
	})
}

// addApprove adds the option that confirms a change.
func addApprove(flags *flagSet) *bool { return flags.Bool(approveOption.name, false) }

// pullState writes the whole state, as it is kept.
func pullState(args []string, stdout, stderr io.Writer) int {
	from, code, ok := parseSource(newFlags("state pull"), args, stderr)
	if !ok {
		return code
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
	if !saved.IsInClear() && isTerminal(raw(stdout)) {
		return failure(stderr, errors.New("the state is encrypted, and a terminal cannot show it: write it in a file, with tofa state pull >FILE. To see what is managed, run tofa show"))
	}
	text, err := saved.Export(recorded)
	if err != nil {
		return failure(stderr, err)
	}
	return printTo(stdout, string(text))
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
	return editState(from, "state push", false, stdout, stderr, func(saved *state.Store, recorded *state.State) (string, error) {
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
