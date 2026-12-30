// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
)

// addReplace adds the option that makes objects again.
func addReplace(flags *flagSet, options *plan.Options) {
	flags.Func("replace", func(text string) error {
		if err := plan.CheckReplaced(text); err != nil {
			return err
		}
		if !slices.Contains(options.Replace, text) {
			options.Replace = append(options.Replace, text)
		}
		return nil
	})
}

// addTarget adds the options that choose resources, actions and modules, or leave them out.
func addTarget(flags *flagSet, choice **plan.Choice) {
	add := func(list func(*plan.Choice) *[]string) func(text string) error {
		return func(text string) error {
			if err := plan.CheckTarget(text); err != nil {
				return err
			}
			if one := list(given(choice)); !slices.Contains(*one, text) {
				*one = append(*one, text)
			}
			return nil
		}
	}
	target := add(func(one *plan.Choice) *[]string { return &one.Targets })
	exclude := add(func(one *plan.Choice) *[]string { return &one.Excludes })
	flags.Func("target", target)
	flags.Func("target-file", eachLine(target))
	flags.Func("exclude", exclude)
	flags.Func("exclude-file", eachLine(exclude))
}

// eachLine gives an option the lines of a file, without the empty ones and those that start
// with #.
func eachLine(set func(text string) error) func(path string) error {
	return func(path string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		none := true
		for i, line := range strings.Split(string(content), "\n") {
			if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
				continue
			}
			none = false
			if err := set(line); err != nil {
				return fmt.Errorf("line %d: %w", i+1, err)
			}
		}
		if none {
			// The command would be about everything.
			return errors.New("the file has no address")
		}
		return nil
	}
}

func (s source) targets() []string {
	if s.options.Choice == nil {
		return nil
	}
	return s.options.Choice.Targets
}

func (s source) excludes() []string {
	if s.options.Choice == nil {
		return nil
	}
	return s.options.Choice.Excludes
}

// checkAddresses tells what is wrong with the options that have an address, and is empty when
// nothing is.
func checkAddresses(options plan.Options) string {
	if options.Choice != nil && len(options.Choice.Targets) > 0 && len(options.Choice.Excludes) > 0 {
		return "-target tells all that is chosen, and -exclude all that is not: give one of them"
	}
	if options.RefreshOnly && options.NoRefresh {
		return "-refresh-only reads what is there, and -refresh=false does not: give one of them"
	}
	return checkReplace(options)
}

// checkReplace tells what is wrong with -replace among the other options, and is empty when
// nothing is.
func checkReplace(options plan.Options) string {
	switch {
	case len(options.Replace) == 0:
	case options.Destroy:
		return "nothing is made again when all is removed: -replace does not go with -destroy"
	case options.RefreshOnly:
		return "nothing is changed with -refresh-only: -replace does not go with it"
	}
	return ""
}

// refuseAddresses refuses, for all the units of a stack together, an option with an address:
// several units can have the same one.
func (s source) refuseAddresses() error {
	if s.unitName != "" {
		return nil
	}
	if len(s.options.Replace) > 0 {
		return errors.New(unitNeeded("-replace"))
	}
	if len(s.targets()) > 0 {
		return errors.New(unitNeeded("-target"))
	}
	if len(s.excludes()) > 0 {
		return errors.New(unitNeeded("-exclude"))
	}
	return nil
}

func unitNeeded(option string) string {
	return fmt.Sprintf("several units of a stack can have the same address: %s needs -unit", option)
}
