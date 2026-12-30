// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
)

// TestValuesOfTheVariables checks which value wins, from the weakest one.
func TestValuesOfTheVariables(t *testing.T) {
	dir := configure(t, `variable "a" { default = "default" }
variable "list" {
  type    = list(number)
  default = []
}
output "a" { value = "a is ${var.a} ${length(var.list)}" }
`)
	files := t.TempDir()
	write := func(dir, name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	shows := func(want string, args ...string) {
		t.Helper()
		stdout, _ := run(t, ExitOK, "\"${var.a} ${length(var.list)}\"", append([]string{"-chdir=" + dir, "console"}, args...)...)
		if stdout != "\""+want+"\"\n" {
			t.Errorf("%v: got %q, want %q", args, stdout, want)
		}
	}
	shows("default 0")
	t.Setenv("TOFA_VAR_a", "environment")
	shows("environment 0")
	write(dir, "tofa.tfvars", "a = \"file\"\nlist = [1, 2]\n")
	shows("file 2")
	write(dir, "tofa.tfvars.json", `{"a": "json"}`)
	shows("json 2")
	write(dir, "b.auto.tfvars", "a = \"b\"\n")
	write(dir, "a.auto.tfvars.json", `{"a": "a"}`)
	write(dir, ".c.auto.tfvars", "a = \"hidden\"\n")
	write(dir, "other.tfvars", "a = \"other\"\n")
	shows("b 2")
	one := write(files, "one.tfvars", "a = \"one\"\nlist = [1]\n")
	shows("one 1", "-var-file="+one)
	shows("option 1", "-var-file="+one, "-var", "a=option")
	shows("one 1", "-var", "a=option", "-var", "list=[]", "-var-file", one)

	other := write(files, "extra.tfvars", "nothing = 1\n")
	_, stderr := run(t, ExitOK, "", "-chdir="+dir, "plan", "-var-file="+other)
	wantContains(t, stderr, "var.nothing, which nothing declares")
	if count := strings.Count(stderr, "var.nothing"); count != 1 {
		t.Errorf("got the warning %d times, want once:\n%s", count, stderr)
	}
	for text, want := range map[string]string{
		"a = [\n": "bad.tfvars", "a = var.list\n": "Variables not allowed", "b {}\n": "", "list = \"secret text\"\n": "does not have the expected type",
	} {
		bad := write(files, "bad.tfvars", text)
		_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan", "-var-file="+bad)
		wantContains(t, stderr, want)
		if strings.Contains(stderr, "secret text") {
			t.Errorf("the value is shown:\n%s", stderr)
		}
	}
	run(t, ExitError, "", "-chdir="+dir, "plan", "-var-file="+filepath.Join(files, "none"))
	write(dir, "tofa.tfvars", "a = [\n")
	run(t, ExitError, "", "-chdir="+dir, "plan")
}

// TestSavedPlanKeepsTheValuesOfTheFiles checks that a saved plan needs them no more.
func TestSavedPlanKeepsTheValuesOfTheFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motd")
	dir := configure(t, "variable \"text\" {}\nhost \"me\" { connection = \"local\" }\nresource \"file\" \"motd\" {\n  host = host.me\n  path = \""+path+"\"\n  content = var.text\n}\n")
	values, saved := filepath.Join(dir, "tofa.tfvars"), filepath.Join(t.TempDir(), "plan")
	if err := os.WriteFile(values, []byte("text = \"from the file\"\nmore = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out="+saved)
	if err := os.Remove(values); err != nil {
		t.Fatal(err)
	}
	run(t, ExitError, "", "-chdir="+dir, "apply", "-var-file=/dev/null", saved+"x")
	run(t, ExitOK, "", "-chdir="+dir, "apply", saved)
	wantText(t, path, "from the file")
}

func TestAskValues(t *testing.T) {
	missing := []*config.Variable{{Name: "a", Description: "What it is."}, {Name: "b", Sensitive: true}}
	typed := strings.NewReader("one = 1\r\ntwo\nyes\n")
	var stderr strings.Builder
	given, err := askValues(&view{terminal: typed}, missing, &stderr)
	if err != nil || given["a"] != "one = 1" || given["b"] != "two" {
		t.Errorf("got %q and %v", given, err)
	}
	wantContains(t, stderr.String(), "var.a\n  What it is.\n  Value: ")
	if typed.Len() != len("yes\n") {
		t.Errorf("%d characters are left, want those of the next answer", typed.Len())
	}
	if _, err := askValues(&view{terminal: typed}, missing, &stderr); err == nil {
		t.Error("got no error for a value that was not typed")
	}
	for _, shown := range []*view{{}, {terminal: typed, asksNothing: true}, {terminal: typed, onlyEvents: true}} {
		if given, err := askValues(shown, missing, &stderr); err != nil || len(given) > 0 {
			t.Errorf("got %q and %v, want no question", given, err)
		}
	}
}

func TestMissing(t *testing.T) {
	dir := configure(t, "variable \"a\" {}\nvariable \"b\" {}\nvariable \"c\" { default = null }\nvariable \"d\" {}\nvariable \"e\" {}\n")
	t.Setenv("TOFA_VAR_b", "")
	missing := config.Missing(dir, map[string]string{"d": ""}, map[string]config.Given{"e": {}})
	if len(missing) != 1 || missing[0].Name != "a" {
		t.Errorf("got %v, want a alone", missing)
	}
}
