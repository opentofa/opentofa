// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTest(t *testing.T) {
	dir := configure(t, "variable \"mode\" { default = \"0644\" }\nhost \"a\" { address = \"nowhere.invalid\" }\n"+
		"resource \"file\" \"a\" {\n  host = host.a\n  path = \"/a\"\n  content = \"\"\n  mode = var.mode\n}\n")
	tests := filepath.Join(dir, "tests")
	if err := os.Mkdir(tests, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tests, "a.hcl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const mode = "run \"mode\" {\n  variables { mode = \"abc\" }\n"

	write(mode + "  expect_error = \"mode\"\n}\nrun \"path\" {\n  assert { condition = file.a.path == \"/a\" }\n}\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "test")
	wantContains(t, stdout, "a.hcl mode: pass\na.hcl path: pass\nTests: 2 passed, 0 failed.\n")

	write(mode + "}\nrun \"path\" {\n  assert { condition = file.a.path == \"/b\" }\n}\n")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "test")
	wantContains(t, stdout, "Tests: 0 passed, 2 failed.\n")
	wantContains(t, stderr, "a.hcl line 5")
	wantContains(t, stderr, "file.a.path is \"/a\"")
	wantContains(t, stderr, "main.hcl line 7")

	_, stderr = run(t, ExitError, "", "-chdir="+dir, "test", "-var", "mode=0600")
	wantContains(t, stderr, "no -var")
	run(t, ExitError, "", "-chdir="+t.TempDir(), "test")
	if _, err := os.Stat(filepath.Join(dir, ".tofa")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no state", err)
	}
}
