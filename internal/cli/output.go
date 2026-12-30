// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// showOutput writes the outputs of the last apply. A sensitive one is only
// shown when it is asked by its name, or in JSON.
func showOutput(args []string, stdout, stderr io.Writer) int {
	// The values may be read by a program, or copied.
	stdout = plain(stdout)
	flags := newFlags("output")
	asJSON, asIs := flags.Bool("json", false), flags.Bool("raw", false)
	var from source
	addSource(flags, &from)
	code, ok := parseArguments(flags, args, 0, 1, "", stderr)
	name := flags.Arg(0)
	switch {
	case !ok:
		return code
	case directoryAmong(flags) != "" && strings.ContainsRune(name, filepath.Separator):
		return usageError(stderr, givenDirectory(flags, name))
	case *asIs && *asJSON:
		return usageError(stderr, "output takes either -raw or -json")
	case *asIs && name == "":
		return usageError(stderr, "-raw writes one output: give its name")
	}
	if viewOf(stderr).document != "" && *asIs {
		return usageError(stderr, "output takes either -raw or -json-into")
	}
	return writeDocument(*asJSON, stdout, stderr, func(asJSON bool, stdout io.Writer) int {
		return writeOutputs(from, flags, name, asJSON, *asIs, stdout, stderr)
	})
}

// writeOutputs writes the output that has a name, or all of them.
func writeOutputs(from source, flags *flagSet, name string, asJSON, asIs bool, stdout, stderr io.Writer) int {
	if name == "" && !asJSON && from.unitName == "" {
		return eachUnit(from, stdout, stderr, func(from source) int {
			recorded, err := readState(from)
			if err == nil {
				err = plan.ShowOutputs(stdout, recorded.Outputs, viewOf(stdout).sensitive)
			}
			if err != nil {
				return failure(stderr, err)
			}
			return ExitOK
		})
	}
	saved, err := storeOf(from)
	if err != nil {
		return failure(stderr, err)
	}
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	if name != "" {
		output, ok := recorded.Outputs[name]
		if !ok {
			if isDirectory(name) {
				return usageError(stderr, givenDirectory(flags, name))
			}
			return failure(stderr, fmt.Errorf("the last apply gave no output %q", name))
		}
		text, end := string(output.Value), "\n"
		switch {
		case asIs:
			text, err = plan.RawOutput(output)
			end = ""
		case asJSON:
		default:
			text, err = plan.FormatOutput(output)
		}
		if err != nil {
			return failure(stderr, fmt.Errorf("output.%s: %w", name, err))
		}
		return printTo(stdout, text+end)
	}
	if asJSON {
		all := recorded.Outputs
		if all == nil {
			all = map[string]*state.Output{}
		}
		text, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return failure(stderr, err)
		}
		return printTo(stdout, string(text)+"\n")
	}
	if err := plan.ShowOutputs(stdout, recorded.Outputs, viewOf(stdout).sensitive); err != nil {
		return failure(stderr, err)
	}
	return ExitOK
}
