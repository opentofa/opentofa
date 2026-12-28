// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"strings"
	"testing"
)

func TestOutput(t *testing.T) {
	dir := configure(t, "output \"url\" { value = \"http://a\" }\noutput \"ports\" { value = [80, 443] }\n"+
		"output \"password\" {\n  value = \"hunter2\"\n  sensitive = true\n}\n")
	applied, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	listed, _ := run(t, ExitOK, "", "-chdir="+dir, "output")
	recorded, _ := run(t, ExitOK, "", "-chdir="+dir, "show", "-json")
	for _, text := range []string{applied, listed} {
		wantContains(t, text, "password = (sensitive value)\nports = [80, 443]\nurl = \"http://a\"\n")
	}
	if strings.Contains(applied+listed+recorded, "hunter2") {
		t.Error("the sensitive output is shown")
	}
	for name, want := range map[string]string{"password": "hunter2", "url": "http://a"} {
		if got, _ := run(t, ExitOK, "", "-chdir="+dir, "output", "-raw", name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	if got, _ := run(t, ExitOK, "", "-chdir="+dir, "output", "-json", "url"); got != "\"http://a\"\n" {
		t.Errorf("got %q, want JSON", got)
	}
	got, _ := run(t, ExitOK, "", "-chdir="+dir, "output", "-json")
	wantContains(t, got, "hunter2")
	_, got = run(t, ExitError, "", "-chdir="+dir, "output", "-raw", "none")
	wantContains(t, got, "no output \"none\"")
}

func TestNoOutput(t *testing.T) {
	dir := configure(t, "")
	if got, _ := run(t, ExitOK, "", "-chdir="+dir, "output", "-json"); got != "{}\n" {
		t.Errorf("got %q, want an empty object", got)
	}
}
