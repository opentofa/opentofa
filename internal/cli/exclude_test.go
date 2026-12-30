// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAddressesOfAFile(t *testing.T) {
	root := t.TempDir()
	text := "host \"me\" { connection = \"local\" }\n"
	for _, name := range []string{"a", "b", "c"} {
		text += fmt.Sprintf("resource \"file\" %q {\n  host = host.me\n  path = %q\n  content = \"x\"\n}\n", name, filepath.Join(root, name))
	}
	dir := configure(t, text)
	list := filepath.Join(t.TempDir(), "list")
	write := func(text string) {
		if err := os.WriteFile(list, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("# the first ones\n\n  file.a  \r\nfile.b\n")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-target-file="+list)
	wantContains(t, stdout, "Left out by -target=file.a -target=file.b: hosts: 0, resources and actions: 1.")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-exclude-file", list)
	wantAbsent(t, filepath.Join(root, "a"))
	wantText(t, filepath.Join(root, "c"), "x")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history")
	wantContains(t, stdout, "without file.a, file.b")
	run(t, ExitOK, "", "-chdir="+dir, "refresh", "-exclude=file.c")
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-exclude=file.c")
	wantText(t, filepath.Join(root, "c"), "x")

	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan", "-target=file.a", "-exclude=file.b")
	wantContains(t, stderr, "give one of them")
	write("file.a\nfile\n")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan", "-exclude-file="+list)
	wantContains(t, stderr, "line 2")
	write("# nothing\n")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "destroy", "-auto-approve", "-target-file="+list)
	wantContains(t, stderr, "the file has no address")
	wantText(t, filepath.Join(root, "c"), "x")
	run(t, ExitError, "", "-chdir="+dir, "destroy", "-refresh-only")
	list = filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out="+list)
	run(t, ExitError, "", "-chdir="+dir, "apply", "-exclude=file.a", list)
}
