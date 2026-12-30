// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFmt(t *testing.T) {
	dir := configure(t, "a=1\n")
	t.Chdir(dir)
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	want := func(path, text string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != text {
			t.Errorf("%s: got %q and %v, want %q", path, got, err, text)
		}
	}
	wantOut := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	write("tests/a.hcl", "b=1\n")
	write("units/web/main.hcl", "c=1\n")

	stdout, stderr := run(t, exitOtherFormat, "", "fmt", "-check")
	wantOut(stdout, "main.hcl\ntests/a.hcl\n")
	wantContains(t, stderr, "2 files are not in the canonical format")
	diff := "--- main.hcl\n+++ main.hcl\n@@ -1 +1 @@\n-a=1\n+a = 1\n"
	stdout, _ = run(t, ExitOK, "", "fmt", "-diff", "main.hcl")
	wantOut(stdout, "main.hcl\n"+diff)
	want("main.hcl", "a = 1\n")
	write("main.hcl", "a=1\n")
	stdout, _ = run(t, ExitOK, "", "fmt", "-write=false", "-list=false", "-diff", "main.hcl")
	wantOut(stdout, diff)
	want("main.hcl", "a=1\n")
	stdout, _ = run(t, ExitOK, "", "fmt", "-write=false", "main.hcl")
	wantOut(stdout, "main.hcl\n")
	stdout, stderr = run(t, exitOtherFormat, "", "fmt", "-check", "-diff", "main.hcl")
	wantOut(stdout, "main.hcl\n"+diff)
	wantContains(t, stderr, "1 file is not in the canonical format")
	want("main.hcl", "a=1\n")

	if err := os.Chmod("main.hcl", 0o640); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "fmt")
	wantOut(stdout, "main.hcl\ntests/a.hcl\n")
	want("main.hcl", "a = 1\n")
	want("tests/a.hcl", "b = 1\n")
	want("units/web/main.hcl", "c=1\n")
	if info, err := os.Stat("main.hcl"); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("got %v and %v, want the permissions kept", info, err)
	}

	// What is already formatted is not written again.
	former := time.Unix(1000, 0)
	if err := os.Chtimes("main.hcl", former, former); err != nil {
		t.Fatal(err)
	}
	stdout, _ = run(t, ExitOK, "", "fmt", "-recursive", ".", "main.hcl", "units")
	wantOut(stdout, "units/web/main.hcl\n")
	want("units/web/main.hcl", "c = 1\n")
	if info, err := os.Stat("main.hcl"); err != nil || !info.ModTime().Equal(former) {
		t.Errorf("got %v and %v, want a file left as it was", info, err)
	}
	stdout, stderr = run(t, ExitOK, "", "fmt", "-check", "-recursive")
	wantOut(stdout+stderr, "")

	write("tofa.tfvars", "a=1\n")
	stdout, _ = run(t, ExitOK, "", "fmt", "-list=false")
	wantOut(stdout, "")
	want("tofa.tfvars", "a = 1\n")
}

func TestFmtLeaves(t *testing.T) {
	dir := configure(t, "a=1\n")
	path := func(name string) string { return filepath.Join(dir, name) }
	wrong := "locals {\n  a=\n}\n"
	for name, text := range map[string]string{"bad.hcl": wrong, "protected.hcl": "b=1\n", "shared.txt": "c=1\n"} {
		if err := os.WriteFile(path(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Chmod(path("protected.hcl"), 0o400), os.Symlink("shared.txt", path("link.hcl")), os.Symlink("missing", path("broken.hcl"))); err != nil {
		t.Fatal(err)
	}
	stdout, stderr := run(t, exitNotFormatted, "", "fmt", dir)
	wantContains(t, stderr, "bad.hcl line 2")
	wantContains(t, stderr, "broken.hcl")
	wantContains(t, stdout, path("link.hcl")+"\n"+path("main.hcl")+"\n")
	contents := map[string]string{"main.hcl": "a = 1\n", "bad.hcl": wrong, "shared.txt": "c = 1\n"}
	if os.Geteuid() != 0 {
		wantContains(t, stderr, "protected.hcl: permission denied")
		contents["protected.hcl"] = "b=1\n"
	}
	for name, text := range contents {
		if got, err := os.ReadFile(path(name)); err != nil || string(got) != text {
			t.Errorf("%s: got %q and %v, want %q", name, got, err, text)
		}
	}
	if info, err := os.Lstat(path("link.hcl")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("got %v and %v, want the link kept", info, err)
	}
	if left, err := filepath.Glob(path(".tofa-*")); err != nil || len(left) > 0 {
		t.Errorf("got the temporary files %v, %v", left, err)
	}
}

func TestFmtStandardInput(t *testing.T) {
	stdout, _ := run(t, ExitOK, "a=1\n", "fmt", "-")
	if stdout != "a = 1\n" {
		t.Errorf("got %q", stdout)
	}
	stdout, _ = run(t, ExitOK, "a = 1\n", "fmt", "-check", "-")
	if stdout != "" {
		t.Errorf("got %q, want nothing", stdout)
	}
	stdout, _ = run(t, exitOtherFormat, "a=1\n", "fmt", "-check", "-")
	if stdout != "" {
		t.Errorf("got %q", stdout)
	}
	stdout, stderr := run(t, exitNotFormatted, "a=\n", "fmt", "-")
	if stdout != "" {
		t.Errorf("got %q, want nothing", stdout)
	}
	wantContains(t, stderr, "<stdin> line 1")
}

func TestFmtUsage(t *testing.T) {
	for _, args := range [][]string{{"-", "main.hcl"}, {"-recursive", "-"}, {"-var", "a=b"}} {
		run(t, ExitError, "", append([]string{"fmt"}, args...)...)
	}
	stdout, _ := run(t, ExitOK, "", "fmt", "-help")
	if stdout != helpOf("fmt") {
		t.Errorf("got %q, want the help", stdout)
	}
	t.Setenv("TOFA_CACHE_DIR", configure(t, "a=1\n"))
	_, stderr := run(t, exitNotFormatted, "", "fmt", os.Getenv("TOFA_CACHE_DIR"))
	wantContains(t, stderr, "in the cache")
}
