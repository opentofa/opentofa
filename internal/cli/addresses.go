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
	return nil
}

func unitNeeded(option string) string {
	return fmt.Sprintf("several units of a stack can have the same address: %s needs -unit", option)
}
