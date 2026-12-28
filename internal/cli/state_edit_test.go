// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"testing"
)

func TestStateRemoveOfAHost(t *testing.T) {
	for _, name := range []string{"file.motd", "host.me"} {
		t.Run(name, func(t *testing.T) {
			dir, path := managed(t)
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "rm", name)
			wantContains(t, stdout, "file.motd: forgotten")
			if _, err := os.Stat(path); err != nil {
				t.Errorf("got %v, want the file to stay", err)
			}
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
			wantContains(t, stdout, "Plan: 1 to adopt.")
			_, stderr := run(t, ExitError, "", "-chdir="+dir, "state", "rm", name)
			wantContains(t, stderr, "nothing in the state is "+name)
		})
	}
}
