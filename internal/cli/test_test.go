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

	_, stderr = run(t, ExitError, "", "-chdir="+dir, "test", "-unit", "a")
	wantContains(t, stderr, "no -unit")
	run(t, ExitError, "", "-chdir="+t.TempDir(), "test")
	if _, err := os.Stat(filepath.Join(dir, ".tofa")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no state", err)
	}
}

func TestTestOptions(t *testing.T) {
	dir := configure(t, "variable \"a\" {}\nvariable \"size\" {\n  type = number\n  default = 1\n}\nvariable \"key\" {\n  sensitive = true\n  default = \"s3cret\"\n}\n"+
		"output \"a\" { value = \"${var.a} ${var.size}\" }\noutput \"key\" {\n  value = var.key\n  sensitive = true\n}\n")
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	at := "-chdir=" + dir
	write("tests/one.hcl", "run \"of_the_command\" {\n  assert { condition = output.a == \"command 2\" }\n}\n")
	write("tests/two.hcl", "variables { a = \"file\" }\nrun \"of_the_file\" {\n  assert { condition = output.a == \"file 2\" }\n}\n")
	run(t, ExitError, "", at, "test")
	stdout, _ := run(t, ExitOK, "", at, "test", "-var=a=command", "-var=size=2")
	wantContains(t, stdout, "Tests: 2 passed")
	values := write("values/a.tfvars", "a = \"command\"\nsize = 2\nother = 1\n")
	run(t, ExitOK, "", at, "test", "-var-file="+values)
	_, stderr := run(t, ExitError, "", at, "test", "-var=a=command", "-var=size=x")
	wantContains(t, stderr, "size")
	_, stderr = run(t, ExitError, "", at, "test", "-var=none=1")
	wantContains(t, stderr, "var.none")

	stdout, _ = run(t, ExitOK, "", at, "test", "-var=size=2", "-filter=tests/two.hcl", "-verbose")
	wantContains(t, stdout, "two.hcl of_the_file evaluates:\n  output.a = \"file 2\"\n  output.key = (sensitive value)\ntwo.hcl of_the_file: pass\n")
	wantContains(t, stdout, "Tests: 1 passed")
	_, stderr = run(t, ExitError, "", at, "test", "-filter=two.hcl")
	wantContains(t, stderr, "names no file of tests")
	write("checks/three.hcl", "run \"three\" {\n  assert { condition = true }\n}\n")
	stdout, _ = run(t, ExitOK, "", at, "test", "-var=a=1", "-test-directory=checks", "-filter=checks/three.hcl")
	wantContains(t, stdout, "three.hcl three: pass")
}
