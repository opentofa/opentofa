// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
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

// withOutputs is a configuration with outputs of several types.
const withOutputs = "output \"url\" { value = \"http://a\" }\noutput \"ports\" { value = [80, 443] }\noutput \"port\" { value = 80.5 }\noutput \"on\" { value = true }\n" +
	"output \"nothing\" { value = null }\noutput \"password\" {\n  value = \"hunter2\\n\"\n  sensitive = true\n}\n"

func TestOutputByName(t *testing.T) {
	dir := configure(t, withOutputs)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	t.Chdir(dir)
	for line, want := range map[string]string{
		"url": "\"http://a\"\n", "ports": "[80, 443]\n", "password": "\"hunter2\\n\"\n", "-json url": "\"http://a\"\n", "-json ports": "[80,443]\n",
		"-raw url": "http://a", "-raw port": "80.5", "-raw on": "true", "-raw password": "hunter2\n",
	} {
		if got, _ := run(t, ExitOK, "", append([]string{"output"}, strings.Fields(line)...)...); got != want {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
	}
	for _, tt := range []struct {
		code       int
		line, want string
	}{
		{ExitError, "none", "no output \"none\""},
		{ExitError, "-raw ports", "output.ports: it has several values"},
		{ExitError, "-raw nothing", "output.nothing: it is null"},
		{ExitUsage, "-raw", "give its name"},
		{ExitUsage, "-raw -json url", "either -raw or -json"},
		{ExitUsage, "url more", "unexpected argument \"more\""},
		{ExitUsage, "-name=url", "not defined: -name"},
	} {
		stdout, stderr := run(t, tt.code, "", append([]string{"output"}, strings.Fields(tt.line)...)...)
		wantContains(t, stderr, tt.want)
		if stdout != "" {
			t.Errorf("%s: got %q, want nothing", tt.line, stdout)
		}
	}
}

// TestOutputOrDirectory has directories with the name of an output, or not.
func TestOutputOrDirectory(t *testing.T) {
	parent := configure(t, withOutputs)
	run(t, ExitOK, "", "-chdir="+parent, "apply", "-auto-approve")
	for _, name := range []string{"url", "web"} {
		if err := os.Mkdir(filepath.Join(parent, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(parent)
	if got, _ := run(t, ExitOK, "", "output", "url"); got != "\"http://a\"\n" {
		t.Errorf("got %q, want the output", got)
	}
	_, stderr := run(t, ExitUsage, "", "output", "web")
	wantContains(t, stderr, "To work on web: tofa -chdir=web output\n")
	_, stderr = run(t, ExitUsage, "", "output", "-json", "./url")
	wantContains(t, stderr, "To work on ./url: tofa -chdir=url output -json\n")
}

func TestOutputOfAUnit(t *testing.T) {
	live := stackOf(t, map[string]string{"one": withOutputs}, nil)
	rewrite(t, live, "unit \"one\" { source = \"../one\" }\n")
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	if got, _ := run(t, ExitOK, "", "-chdir="+live, "output", "-raw", "-unit", "one", "url"); got != "http://a" {
		t.Errorf("got %q", got)
	}
	t.Chdir(live)
	if got, _ := run(t, ExitOK, "", "output", "-unit", "one", "url"); got != "\"http://a\"\n" {
		t.Errorf("got %q", got)
	}
	_, stderr := run(t, ExitError, "", "output", "url")
	wantContains(t, stderr, "name one of its units with -unit")
}
