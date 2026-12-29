// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state/statetest"
)

// neighbours writes two configurations next to each other and returns their
// directories.
func neighbours(t *testing.T, network, web string) (networkDir, webDir string) {
	t.Helper()
	parent := t.TempDir()
	for name, text := range map[string]string{"network": network, "web": web} {
		if err := os.Mkdir(filepath.Join(parent, name), 0o700); err != nil {
			t.Fatal(err)
		}
		rewrite(t, filepath.Join(parent, name), text)
	}
	return filepath.Join(parent, "network"), filepath.Join(parent, "web")
}

func TestRemoteState(t *testing.T) {
	server := statetest.New(t)
	const outputs = "output \"motd\" { value = \"hello\\n\" }\noutput \"token\" {\n  value = \"hunter2\"\n  sensitive = true\n}\n"
	const directory = "remote_state \"network\" { source = \"../network\" }\n"
	tests := []struct{ name, network, remote string }{
		{"local", outputs, directory},
		{"bucket of the directory", stateBlock(server) + outputs, directory},
		{"in clear", inClear + outputs, directory},
		{"bucket", stateBlock(server) + outputs, "remote_state \"network\" {\n" + stateBlock(server) + "}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := t.TempDir()
			web := tt.remote + fmt.Sprintf("host \"me\" { connection = \"local\" }\n"+
				"resource \"file\" \"motd\" {\n  host = host.me\n  path = \"%[1]s/motd\"\n  content = remote_state.network.motd\n}\n"+
				"resource \"file\" \"token\" {\n  host = host.me\n  path = \"%[1]s/token\"\n  content = remote_state.network.token\n}\n", files)
			network, dir := neighbours(t, tt.network, web)
			if tt.name == "bucket" {
				// The former test left a state there.
				run(t, ExitOK, "", "-chdir="+network, "destroy", "-auto-approve")
			} else {
				_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan")
				// The lines are cut where the path of the test makes them end.
				wantContains(t, strings.Join(strings.Fields(stderr), " "), "apply that configuration first")
			}
			run(t, ExitOK, "", "validate", dir)
			run(t, ExitOK, "", "-chdir="+network, "apply", "-auto-approve")
			planned, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
			applied, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
			shown, _ := run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
			wantContains(t, planned, "hello")
			if strings.Contains(planned+applied+shown, "hunter2") {
				t.Error("the sensitive output is shown")
			}
			for name, want := range map[string]string{"motd": "hello\n", "token": "hunter2"} {
				if got, err := os.ReadFile(filepath.Join(files, name)); err != nil || string(got) != want {
					t.Errorf("%s: got %q (%v), want %q", name, got, err, want)
				}
			}
			run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
		})
	}
}

// TestRemoteStateReachesNothing checks and tests a configuration whose other
// state cannot be read.
func TestRemoteStateReachesNothing(t *testing.T) {
	server := statetest.New(t)
	dir := configure(t, "remote_state \"network\" {\n"+stateBlock(server)+"}\nhost \"web\" { address = remote_state.network.address }\n"+
		"resource \"file\" \"a\" {\n  host = host.web\n  path = \"/a\"\n  content = remote_state.network.text\n}\n")
	if err := os.Mkdir(filepath.Join(dir, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "run \"path\" {\n  assert { condition = file.a.path == \"/a\" }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "tests", "a.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	server.Always(statetest.Denied)
	run(t, ExitOK, "", "validate", dir)
	run(t, ExitOK, "", "-chdir="+dir, "test")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan")
	wantContains(t, stderr, "Cannot read remote_state.network")
}
