// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"slices"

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

// addTarget adds the option that chooses resources, actions and modules.
func addTarget(flags *flagSet, choice **plan.Choice) {
	flags.Func("target", func(text string) error {
		if err := plan.CheckTarget(text); err != nil {
			return err
		}
		if one := given(choice); !slices.Contains(one.Targets, text) {
			one.Targets = append(one.Targets, text)
		}
		return nil
	})
}

func (s source) targets() []string {
	if s.options.Choice == nil {
		return nil
	}
	return s.options.Choice.Targets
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
	return nil
}

func unitNeeded(option string) string {
	return fmt.Sprintf("several units of a stack can have the same address: %s needs -unit", option)
}
