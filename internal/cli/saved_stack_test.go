// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

// planOfStack is what the JSON of the plan of a stack has.
type planOfStack struct {
	Destroy bool
	Units   []struct {
		Name   string
		Reason string
		Plan   *struct {
			Changes []struct{ Address, Action string }
		}
	}
}

func (p planOfStack) summary() string {
	var parts []string
	for _, unit := range p.Units {
		text := unit.Name + ":"
		if unit.Plan == nil {
			text += " " + unit.Reason
		} else {
			for _, change := range unit.Plan.Changes {
				text += " " + change.Action
			}
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "; ")
}

func wantPlanned(t *testing.T, text, want string) {
	t.Helper()
	var got planOfStack
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%v in:\n%s", err, text)
	}
	if got.summary() != want {
		t.Errorf("got %q, want %q", got.summary(), want)
	}
}

// changeStack replaces a text of the stack.
func changeStack(t *testing.T, dir, before, after string) {
	t.Helper()
	path := filepath.Join(dir, "stack.hcl")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), before) {
		t.Fatalf("no %q in the stack", before)
	}
	overwrite(t, path, strings.Replace(string(text), before, after, 1))
}

func TestSavedPlanOfAStack(t *testing.T) {
	for name, block := range map[string]func(t *testing.T) func(string) string{
		"here":     func(*testing.T) func(string) string { return func(string) string { return "" } },
		"in clear": func(*testing.T) func(string) string { return func(string) string { return inClear } },
		"bucket": func(t *testing.T) func(string) string {
			server := statetest.New(t)
			return func(name string) string {
				return strings.Replace(stateBlock(server), `"web"`, `"`+name+`"`, 1)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			parent, files := environments(t, block(t))
			prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")

			// Nothing is known yet of what the network gives.
			stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan", "-out", file)
			wantContains(t, stdout, "== unit.web\nNot planned: it needs unit.network, not applied yet.\n")
			wantContains(t, stdout, "Apply it with: tofa -chdir="+prod+" apply "+file)
			shown, _, _ := strings.Cut(stdout, "\nThe plan is saved")
			if got, _ := run(t, ExitOK, "", "show", file); got != shown {
				t.Errorf("show: got:\n%s\nwant:\n%s", got, shown)
			}
			stdout, _ = run(t, ExitOK, "", "show", "-json", file)
			wantPlanned(t, stdout, "network: create; web: it needs unit.network, not applied yet")
			if strings.Contains(stdout, `"after /`) {
				t.Errorf("a sensitive value is in:\n%s", stdout)
			}
			// A plan in clear is the one of the working directory.
			t.Chdir(prod)
			_, stderr := run(t, ExitOK, "", "apply", file)
			wantContains(t, stderr, "left as they are, because they were not planned: unit.web.")
			wantText(t, files+"/prod/network", "prod")
			wantAbsent(t, files+"/prod/web")

			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan", "-json", "-out", file)
			wantPlanned(t, stdout, "network:; web: create")
			run(t, ExitOK, "", "apply", file)
			wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")
			// It is done once.
			_, stderr = run(t, ExitError, "", "apply", file)
			wantContains(t, stderr, "the state of unit.web changed since the plan was made")

			// The outputs that the web reads change with the network.
			changeStack(t, prod, `text = "prod"`, `text = "new"`)
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan", "-json", "-out", file)
			wantPlanned(t, stdout, "network: update; web: it reads what the plan of unit.network changes (text)")
			run(t, ExitOK, "", "apply", file)
			wantText(t, files+"/prod/network", "new")
			wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")

			run(t, ExitOK, "", "-chdir="+prod, "plan", "-destroy", "-out", file)
			stdout, _ = run(t, ExitOK, "", "show", "-json", file)
			wantPlanned(t, stdout, "web: delete; network: delete")
			run(t, ExitOK, "", "apply", file)
			wantAbsent(t, files+"/prod/network")
			wantAbsent(t, files+"/prod/web")
			stdout, _ = run(t, ExitOK, "", "-chdir="+prod, "plan", "-destroy", "-json")
			wantPlanned(t, stdout, "web: nothing to remove; network: nothing to remove")
		})
	}
}

// TestSavedPlanOfAStackThatChanged changes something between the plan and the apply.
func TestSavedPlanOfAStackThatChanged(t *testing.T) {
	const unread = "unit \"last\" {\n  source = \"../units/file\"\n  inputs = { dir = local.dir, name = \"last\", text = \"a\" }\n  depends_on = [unit.web]\n}\n"
	for _, tt := range []struct {
		name string
		// between is done after the plan.
		between func(t *testing.T, prod, files string)
		want    string
		// web and last are what their files have in the end, empty for none.
		web, last string
	}{
		{"nothing", func(*testing.T, string, string) {}, "", "new", "a"},
		{"the state of a unit", func(t *testing.T, prod, _ string) {
			changeStack(t, prod, `name = "last", text = "a"`, `name = "last", text = "b"`)
			run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve", "-unit", "last")
		}, "the state of unit.last changed since the plan was made", "old", "b"},
		{"a machine", func(t *testing.T, _, files string) {
			overwrite(t, files+"/prod/web", "by hand")
		}, "file.a: update, but not from or to the same thing", "by hand", ""},
		{"the configuration", func(t *testing.T, prod, _ string) {
			changeStack(t, prod, `text = "new"`, `text = "other"`)
		}, "", "new", "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent, files := environments(t, func(string) string { return "" })
			prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
			changeStack(t, prod, `text = "after ${unit.network.path} ${unit.network.text}"`, `text = "old"`)
			changeStack(t, prod, `text = "old" }`+"\n}\n", `text = "old" }`+"\n}\n"+unread)
			run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
			changeStack(t, prod, `text = "old"`, `text = "new"`)
			run(t, ExitOK, "", "-chdir="+prod, "destroy", "-auto-approve", "-unit", "last")
			stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan", "-json", "-out", file)
			wantPlanned(t, stdout, "web: update; last: create; network:")
			tt.between(t, prod, files)
			code := ExitOK
			if tt.want != "" {
				code = ExitError
			}
			_, stderr := run(t, code, "", "-chdir="+prod, "apply", file)
			wantContains(t, stderr, tt.want)
			for name, want := range map[string]string{"web": tt.web, "last": tt.last} {
				if want == "" {
					wantAbsent(t, files+"/prod/"+name)
				} else {
					wantText(t, files+"/prod/"+name, want)
				}
			}
		})
	}
}

// TestSavedPlanOfAStackIsTrusted refuses a plan in clear when the stack keeps its states
// encrypted.
func TestSavedPlanOfAStackIsTrusted(t *testing.T) {
	parent, files := environments(t, func(string) string { return inClear })
	prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-out", file)
	// Anyone can write such a file, with the directory of a stack in clear: it only
	// counts where the command runs.
	replaceIn(t, file, `".tofa/`, `"`+prod+"/.tofa/")
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"apply", file}, {"init", "-plan=" + file}} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, "It is only applied from this directory: tofa -chdir="+prod)
	}
	wantAbsent(t, files+"/prod/network")
	t.Chdir(prod)
	stdout, _ := run(t, ExitOK, "", "init", "-plan="+file)
	wantContains(t, stdout, "It has no plan to install anything for.")
	run(t, ExitUsage, "", "init", "-upgrade", "-plan="+file)
	run(t, ExitUsage, "", "apply", "-unit", "network", file)
	run(t, ExitUsage, "", "apply", "-var", "a=b", file)
	changeStack(t, prod, "encrypted = false", "encrypted = true")
	for _, args := range [][]string{{"apply", file}, {"init", "-plan=" + file}} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, "anyone may have written it")
	}
	wantAbsent(t, files+"/prod/network")
}

// TestSavedPlanOfAProtectedStack saves nothing when a unit cannot be planned at all.
func TestSavedPlanOfAProtectedStack(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	unit := filepath.Join(parent, "units", "file", "main.hcl")
	text, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(t, unit, strings.Replace(string(text), "  host    = host.me\n", "  host    = host.me\n  lifecycle { prevent_destroy = true }\n", 1))
	run(t, ExitError, "", "-chdir="+prod, "plan", "-destroy", "-out", file)
	wantAbsent(t, file)
}

// TestSavedPlanOfAStackChecksWhatItReads has the outputs of a unit change between the
// first check of the states and the unit that reads them.
func TestSavedPlanOfAStackChecksWhatItReads(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	changeStack(t, prod, `text = "after`, `text = "then`)
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-out", file)
	_, saved, key, err := readPlan(file)
	if err != nil {
		t.Fatal(err)
	}
	// As if the network gave something else than its plan told.
	for _, unit := range saved.Units {
		for _, output := range unit.Read["network"].Outputs {
			output.Value = json.RawMessage(`"other"`)
		}
	}
	t.Chdir(prod)
	var stdout, stderr strings.Builder
	if code := applySavedStack(source{}, saved, key, &stdout, &stderr); code != ExitError {
		t.Errorf("got %d", code)
	}
	wantContains(t, stderr.String(), "unit.network gives something else than when the plan was made (path, text)")
	wantText(t, files+"/prod/web", "after "+files+"/prod/network prod!")
}

// TestSavedPlanOfAStackWithoutWorkspace refuses a workspace, which a stack has not.
func TestSavedPlanOfAStackWithoutWorkspace(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	t.Setenv("TOFA_WORKSPACE", "test")
	_, stderr := run(t, ExitError, "", "-chdir="+prod, "plan", "-out", file)
	wantContains(t, stderr, "a stack has no workspaces")
	wantAbsent(t, file)
	t.Setenv("TOFA_WORKSPACE", "")
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-out", file)
	// The plan has its own places: the one of the environment does not move them.
	t.Setenv("TOFA_WORKSPACE", "test")
	run(t, ExitOK, "", "-chdir="+prod, "apply", file)
	t.Setenv("TOFA_WORKSPACE", "")
	wantText(t, files+"/prod/network", "prod")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "show", "-json", "-unit", "network")
	wantContains(t, stdout, "file.a")
}

// TestSavedRefreshOfAStack saves what refresh would record of each unit.
func TestSavedRefreshOfAStack(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	overwrite(t, files+"/prod/web", "by hand")
	run(t, ExitOK, "", "-chdir="+prod, "plan", "-refresh-only", "-out", file)
	run(t, ExitOK, "", "-chdir="+prod, "apply", file)
	wantText(t, files+"/prod/web", "by hand")
	stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan", "-refresh-only")
	if strings.Contains(stdout, "Plan: ") {
		t.Errorf("got something left to record:\n%s", stdout)
	}
	overwrite(t, files+"/prod/web", "again")
	run(t, ExitOK, "", "-chdir="+prod, "refresh")
	wantText(t, files+"/prod/web", "again")
}

// TestSavedPlanOfAStackAfterAStateEdit refuses the whole plan once a command edited the
// state of a unit, even of one that was not planned.
func TestSavedPlanOfAStackAfterAStateEdit(t *testing.T) {
	for _, tt := range []struct {
		name, unit string
		edit       []string
	}{
		{"rm", "network", []string{"state", "rm", "-unit", "network", "file.a"}},
		{"mv", "network", []string{"state", "mv", "-unit", "network", "file.a", "file.b"}},
		{"taint", "web", []string{"taint", "-unit", "web", "file.a"}},
		{"rm of the other one", "web", []string{"state", "rm", "-unit", "web", "file.a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent, files := environments(t, func(string) string { return "" })
			prod, file := filepath.Join(parent, "prod"), filepath.Join(t.TempDir(), "plan")
			run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
			changeStack(t, prod, `text = "prod"`, `text = "new"`)
			stdout, _ := run(t, ExitOK, "", "-chdir="+prod, "plan", "-json", "-out", file)
			wantPlanned(t, stdout, "network: update; web: it reads what the plan of unit.network changes (text)")
			// These commands work on the current directory.
			t.Chdir(prod)
			run(t, ExitOK, "", tt.edit...)
			_, stderr := run(t, ExitError, "", "apply", file)
			wantContains(t, stderr, "the state of unit."+tt.unit+" changed since the plan was made")
			wantText(t, files+"/prod/network", "prod")
		})
	}
}

// TestSavedPlanOfAStackFromAnotherDirectory only applies a plan from the directory of the
// stack.
func TestSavedPlanOfAStackFromAnotherDirectory(t *testing.T) {
	parent, files := environments(t, func(string) string { return "" })
	prod, here := filepath.Join(parent, "prod"), t.TempDir()
	t.Chdir(here)
	run(t, ExitOK, "", "-chdir", prod, "plan", "-out", "prod.plan")
	_, stderr := run(t, ExitError, "", "apply", filepath.Join(prod, "prod.plan"))
	wantContains(t, stderr, "which is not here")
	wantAbsent(t, filepath.Join(here, ".tofa"))
	run(t, ExitOK, "", "-chdir", prod, "apply", "prod.plan")
	wantText(t, files+"/prod/network", "prod")
}

// TestSavedPlanOfAStackThatWaitsForAMachine has a unit read what a data source of
// another one gives, which is only read after the change of a machine.
func TestSavedPlanOfAStackThatWaitsForAMachine(t *testing.T) {
	objects, files := t.TempDir(), t.TempDir()
	// The file is the object that the data source reads.
	first := func(id string) string {
		return "providers {\n  test = { source = \"./terraform-provider-test\" }\n}\nprovider \"test\" { dir = \"" + objects + "\" }\n" +
			strings.Replace(fileAt(providertest.Path(objects, "d")), `"a\n"`, strconv.Quote(fmt.Sprintf(`{"name":"d","size":1,"id":%q,"secret":"s","rule":[]}`, id)), 1) +
			"data \"test_thing\" \"d\" {\n  name = \"d\"\n  depends_on = [file.a]\n}\noutput \"id\" { value = data.test_thing.d.id }\noutput \"fixed\" { value = \"x\" }\n"
	}
	second := strings.Replace(fileAt(files+"/b"), `"a\n"`, "var.text", 1) + "variable \"text\" { type = string }\n"
	live := stackOf(t, map[string]string{"a": first("1"), "b": second, "c": second}, nil)
	rewrite(t, live, `unit "a" { source = "../a" }
unit "b" {
  source = "../b"
  inputs = { text = unit.a.id }
}
unit "c" {
  source = "../c"
  inputs = { text = unit.a.fixed }
}
`)
	overwrite(t, filepath.Join(live, "..", "c", "main.hcl"), strings.Replace(second, "/b", "/c", 1))
	providertest.Link(t, filepath.Join(live, "..", "a"))
	run(t, ExitOK, "", "-chdir="+live, "apply", "-auto-approve")
	file := filepath.Join(t.TempDir(), "plan")

	// The machine does not change: the value is read, and is the same.
	stdout, _ := run(t, ExitOK, "", "-chdir="+live, "plan", "-json")
	wantPlanned(t, stdout, "a:; b:; c:")

	rewrite(t, filepath.Join(live, "..", "a"), first("2"))
	stdout, _ = run(t, ExitOK, "", "-chdir="+live, "plan", "-json", "-out", file)
	wantPlanned(t, stdout, "a: update; b: it reads what the plan of unit.a changes (id); c:")
	_, stderr := run(t, ExitOK, "", "-chdir="+live, "apply", file)
	wantContains(t, stderr, "left as they are, because they were not planned: unit.b.")
	wantText(t, files+"/b", "1")
	run(t, ExitOK, "", "-chdir="+live, "plan", "-out", file)
	run(t, ExitOK, "", "-chdir="+live, "apply", file)
	wantText(t, files+"/b", "2")
}
