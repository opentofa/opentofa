// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var style = regexp.MustCompile("\x1b\\[[0-9;]*m")

// runInColor runs a command whose outputs show colors, and checks its exit code.
func runInColor(t *testing.T, code int, stdin string, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if got := runFrom(t, args, strings.NewReader(stdin), screen{Writer: &out, colors: true}, screen{Writer: &errs, colors: true}); got != code {
		t.Fatalf("%v: got the exit code %d, want %d\n%s%s", args, got, code, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

func wantPlain(t *testing.T, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(text, "\x1b") {
			t.Errorf("got %q, want no color", text)
		}
	}
}

func TestPlanInColor(t *testing.T) {
	dir, path := managed(t)
	plain, _ := run(t, ExitOK, "", "-chdir="+dir, "plan")
	wantPlain(t, plain)
	painted, _ := runInColor(t, ExitOK, "", "-chdir="+dir, "plan")
	if got := style.ReplaceAllString(painted, ""); got != plain {
		t.Errorf("got %q without its colors, want %q", got, plain)
	}
	wantContains(t, painted, bold+"file.motd on me: "+reset+green+"create"+reset+"\n")
	wantContains(t, painted, "    "+cyan+"@@ -0,0 +1 @@"+reset+"\n    "+green+"+hello"+reset+"\n")
	wantContains(t, painted, bold+"Plan:"+reset+" "+green+"1 to create"+reset+".\n")

	painted, _ = runInColor(t, ExitOK, "yes\n", "-chdir="+dir, "apply")
	wantContains(t, painted, "file.motd: "+green+"create done"+reset+"\n"+green+"Changes applied: 1."+reset+"\n")
	painted, _ = runInColor(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, painted, green+"No changes: ")

	// What is found on the machine cannot act on the terminal.
	overwrite(t, path, "\x1b[32mhello\x1b[0m\n")
	painted, _ = runInColor(t, ExitOK, "", "-chdir="+dir, "plan")
	wantContains(t, painted, yellow+"  drift: changed outside of tofa"+reset+"\n")
	wantContains(t, painted, red+"-\uFFFD[32mhello\uFFFD[0m"+reset+"\n")
	wantContains(t, painted, yellow+"update"+reset+"\n")

	painted, _ = runInColor(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	wantContains(t, painted, red+"delete done"+reset)
}

func TestPaintPlan(t *testing.T) {
	tests := map[string]struct{ text, want string }{
		"two parts of a diff": {
			"    --- found\n    +++ declared\n    @@ -1,2 +1 @@\n     same\n    --- old\n    @@ -9 +8 @@\n    -a\n    \\ No newline at end of file\n    ++b\n    -c\n",
			"    --- found\n    +++ declared\n    " + cyan + "@@ -1,2 +1 @@" + reset + "\n     same\n    " + red + "--- old" + reset + "\n    " + cyan + "@@ -9 +8 @@" + reset +
				"\n    " + red + "-a" + reset + "\n    \\ No newline at end of file\n    " + green + "++b" + reset + "\n    -c\n",
		},
		"values that look like something else": {
			"  content:\n    + a\n    x: create\n    Plan: 1 to create.\n",
			"  content:\n    + a\n    x: create\n    Plan: 1 to create.\n",
		},
		"key of a loop": {
			"file.a[\"b: delete\"] on me: run\n",
			bold + "file.a[\"b: delete\"] on me: " + reset + magenta + "run" + reset + "\n",
		},
		"outputs": {
			"Outputs:\n  a: {\n  b = 1\n}\n\nPlan: only the outputs change.\nThe state is in clear and will be encrypted.\n",
			bold + "Outputs:" + reset + "\n  a: {\n  b = 1\n}\n\n" + bold + "Plan:" + reset + " only the outputs change.\n" + yellow + "The state is in clear and will be encrypted." + reset + "\n",
		},
		"summary": {
			"Plan: 1 to update, 2 to replace, 3 to adopt.\n",
			bold + "Plan:" + reset + " " + yellow + "1 to update" + reset + ", " + red + "2 to replace" + reset + ", " + cyan + "3 to adopt" + reset + ".\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := paintPlan(screen{colors: true}, tt.text); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
			if got := paintPlan(&bytes.Buffer{}, tt.text); got != tt.text {
				t.Errorf("got %q, want the text as it was", got)
			}
		})
	}
}

func TestSavedPlanInColor(t *testing.T) {
	dir, _ := managed(t)
	file := filepath.Join(t.TempDir(), "plan")
	planned, _ := runInColor(t, ExitOK, "", "-chdir="+dir, "plan", "-out", file)
	plain, _ := run(t, ExitOK, "", "show", file)
	wantPlain(t, plain)
	painted, _ := runInColor(t, ExitOK, "", "show", file)
	if painted == plain || !strings.HasPrefix(planned, painted) {
		t.Errorf("got %q, want what plan showed: %q", painted, planned)
	}
	asJSON, _ := runInColor(t, ExitOK, "", "show", "-json", file)
	wantPlain(t, asJSON)
}

func TestMistakesInColor(t *testing.T) {
	_, stderr := runInColor(t, ExitError, "", "validate", configure(t, "resource \"file\" \"motd\" {\n  host = host.web1\n}\n"))
	wantContains(t, stderr, red+"Error"+reset+": ")
	_, stderr = runInColor(t, ExitError, "", "-chdir="+filepath.Join(t.TempDir(), "absent"), "show")
	wantContains(t, stderr, red+"tofa:"+reset+" ")
	_, stderr = runInColor(t, ExitError, "", "unknown")
	wantContains(t, stderr, red+"tofa:"+reset+" there is no command")
}

func TestResultsInColor(t *testing.T) {
	dir, _ := managed(t)
	stdout, _ := runInColor(t, ExitOK, "", "validate", dir)
	if want := green + "The configuration is valid." + reset + "\n"; stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
	module := filepath.Join("..", "..", "examples", "modules", "sysctl")
	stdout, _ = runInColor(t, ExitOK, "", "-chdir="+module, "test")
	wantContains(t, stdout, ": "+green+"pass"+reset+"\n")
}

func TestOutputsForProgramsHaveNoColor(t *testing.T) {
	dir, _ := managed(t)
	if err := os.WriteFile(filepath.Join(dir, "outputs.hcl"), []byte("output \"a\" { value = \"b\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runInColor(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	for _, args := range [][]string{{"show", "-json"}, {"output"}, {"output", "-json"}, {"output", "-raw", "a"}, {"docs"}} {
		stdout, _ := runInColor(t, ExitOK, "", append([]string{"-chdir=" + dir}, args...)...)
		if stdout == "" {
			t.Errorf("%v: got nothing", args)
		}
		wantPlain(t, stdout)
	}
	stdout, _ := runInColor(t, ExitOK, "", "-help")
	wantPlain(t, stdout)
}

func TestNoColorOption(t *testing.T) {
	dir, _ := managed(t)
	file := filepath.Join(t.TempDir(), "plan")
	for _, args := range [][]string{
		{"-no-color", "-chdir=" + dir, "plan"}, {"-chdir=" + dir, "plan", "-no-color"}, {"-chdir=" + dir, "plan", "-no-color", "-out", file}, {"show", "-no-color", file},
		{"-chdir=" + dir, "apply", "-auto-approve", "-no-color=true"}, {"-chdir=" + dir, "show", "-json", "-no-color"}, {"-chdir=" + dir, "state", "rm", "-no-color", "file.motd"}, {"-no-color", "-version"},
	} {
		run(t, ExitOK, "", args...)
		if !disablesColor(args) {
			t.Errorf("%v: got colors, want none", args)
		}
	}
	for _, args := range [][]string{{"plan"}, {"plan", "-no-color=false"}, {"plan", "no-color"}} {
		if disablesColor(args) {
			t.Errorf("%v: got no color, want the usual ones", args)
		}
	}
}
