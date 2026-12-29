// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"io"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// validate checks the configuration of a directory without reaching any
// host.
func validate(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("validate")
	var from source
	addSource(flags, &from)
	if code, ok := parseArguments(flags, args, 0, 1, "", stdout, stderr); !ok {
		return code
	}
	if flags.NArg() == 1 {
		from.dir = flags.Arg(0)
	}
	if from.unitName != "" {
		return usageError(stderr, "validate checks all the units of a stack: it takes no -unit")
	}
	// The units give their outputs to the next ones, without any value.
	outputs := map[string]map[string]config.RemoteOutput{}
	return eachUnit(from, false, stdout, stderr, func(from source) int {
		if from.unit != nil {
			if err := from.give(outputs); err != nil {
				return failure(stderr, err)
			}
		}
		configuration, code := validateOne(from, stdout, stderr)
		if from.unit != nil && code == ExitOK {
			outputs[from.unit.Name] = unknownOutputs(configuration)
		}
		return code
	})
}

// unknownOutputs returns the outputs of a configuration without their values.
func unknownOutputs(configuration *config.Config) map[string]config.RemoteOutput {
	given := map[string]config.RemoteOutput{}
	for output, declared := range configuration.Outputs {
		given[output] = config.RemoteOutput{Value: cty.UnknownVal(declared.Value.Type()), Sensitive: declared.Sensitive}
	}
	return given
}

func validateOne(from source, stdout, stderr io.Writer) (*config.Config, int) {
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	configuration, diags := from.load(engine)
	if !diags.HasErrors() {
		diags = append(diags, plan.Check(configuration)...)
	}
	if code := report(stderr, configuration, diags); code != ExitOK {
		return nil, code
	}
	return configuration, printTo(stdout, "The configuration is valid.\n")
}
