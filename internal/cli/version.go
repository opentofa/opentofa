// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"io"
	"maps"
	"slices"

	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/version"
)

// showVersion writes the version of tofa, and those of the providers that the lock file
// has.
func showVersion(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("version")
	asJSON := flags.Bool("json", false)
	if code, ok := parseArguments(flags, args, 0, 0, "", stderr); !ok {
		return code
	}
	locks, err := registry.ReadLocks(".")
	if err != nil {
		return failure(stderr, err)
	}
	versions := map[string]string{}
	for address, lock := range locks {
		versions[address] = lock.Version
	}
	if *asJSON {
		return printJSON(stdout, stderr, struct {
			jsonHeader
			Platform  string            `json:"platform"`
			Providers map[string]string `json:"providers"`
		}{newJSONHeader(), registry.ThisPlatform.String(), versions})
	}
	text := "tofa " + version.Version + "\non " + registry.ThisPlatform.String() + "\n"
	for _, address := range slices.Sorted(maps.Keys(versions)) {
		text += "+ provider " + address + " " + versions[address] + "\n"
	}
	return printTo(stdout, text)
}
