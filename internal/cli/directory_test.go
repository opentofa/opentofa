// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"testing"
)

// TestDirectoryAsAnArgument checks that a command that is given a directory, as tofu
// takes none, tells what to type instead.
func TestDirectoryAsAnArgument(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := "live/web"
	makeDirectories(t, dir, "a b")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"plan", dir}, "plan takes no directory. To work on live/web: tofa -chdir=live/web plan\n"},
		{[]string{"plan", "a b"}, "tofa '-chdir=a b' plan\n"},
		{[]string{"-chdir=live", "plan", "web"}, "tofa -chdir=live/web plan\n"},
		{[]string{"-chdir=live", "plan", "../a b"}, "tofa '-chdir=a b' plan\n"},
		{[]string{"-chdir=live", "plan", ".."}, "To work on ..: tofa plan\n"},
	} {
		_, stderr := run(t, ExitUsage, "", tt.args...)
		wantContains(t, stderr, tt.want)
	}
}
