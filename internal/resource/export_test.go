// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"path/filepath"
	"testing"
)

// FakeNftables puts the tables of the machine in a temporary directory, and the
// scripts of commands before the ones of the machine. It returns the directory that
// they have in $FAKE, and the one of the copies of the loaded tables.
func FakeNftables(t *testing.T, scripts map[string]string) (dir, copies string) {
	t.Helper()
	rules, loaded, units := nftablesRules, nftablesLoaded, systemdUnits
	t.Cleanup(func() { nftablesRules, nftablesLoaded, systemdUnits = rules, loaded, units })
	work := t.TempDir()
	nftablesRules, nftablesLoaded, systemdUnits = filepath.Join(work, "rules"), filepath.Join(work, "loaded"), t.TempDir()
	return fakeCommands(t, scripts), nftablesLoaded
}
