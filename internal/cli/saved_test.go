// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

func wantText(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s: got %q and %v, want %q", path, got, err, want)
	}
}

func overwrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSavedPlanElsewhere applies a plan where the configuration is another one,
// with a state in a bucket.
func TestSavedPlanElsewhere(t *testing.T) {
	server := statetest.New(t)
	files := t.TempDir()
	text := stateBlock(server) + fmt.Sprintf(`host "me" { connection = "local" }
variable "password" {
  type      = string
  sensitive = true
}
resource "file" "a" {
  host    = host.me
  path    = "%[1]s/a"
  content = var.password
}
resource "file" "b" {
  host    = host.me
  path    = "%[1]s/b"
  content = "hello\n"
}
output "path" { value = file.b.path }
`, files)
	first, second := t.TempDir(), t.TempDir()
	for _, parent := range []string{first, second} {
		if err := os.Mkdir(filepath.Join(parent, "web"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rewrite(t, filepath.Join(first, "web"), text)
	rewrite(t, filepath.Join(second, "web"), "this is not a configuration")
	planFile := filepath.Join(t.TempDir(), "web.plan")

	t.Setenv("TOFA_VAR_password", "hunter2")
	t.Chdir(filepath.Join(first, "web"))
	stdout, _ := run(t, ExitOK, "", "plan", "-out", planFile)
	wantContains(t, stdout, "Apply it with: tofa apply "+planFile)
	shown, _ := run(t, ExitOK, "", "show", planFile)
	wantContains(t, shown, "Plan: 2 to create.")
	if !strings.HasPrefix(stdout, shown) {
		t.Errorf("got %q, want the plan as it was shown, %q", shown, stdout)
	}
	asJSON, _ := run(t, ExitOK, "", "show", "-json", planFile)
	var described struct {
		Changes []struct {
			Address, Action string
			After           struct {
				Values    map[string]string
				SHA256    string
				Sensitive []string
			}
		}
	}
	if err := json.Unmarshal([]byte(asJSON), &described); err != nil {
		t.Fatal(err)
	}
	if len(described.Changes) != 2 {
		t.Fatalf("got %s, want two changes", asJSON)
	}
	a, b := described.Changes[0], described.Changes[1]
	if a.Address != "file.a" || a.Action != "create" || !slices.Equal(a.After.Sensitive, []string{"content"}) || a.After.SHA256 != "" || a.After.Values["mode"] != "0600" {
		t.Errorf("got %+v", a)
	}
	if b.After.SHA256 == "" || b.After.Values["path"] != files+"/b" {
		t.Errorf("got %+v", b)
	}
	sealed, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range []string{shown, asJSON, string(sealed)} {
		if strings.Contains(one, "hunter2") {
			t.Errorf("got the password in %q", one)
		}
	}

	t.Chdir(filepath.Join(second, "web"))
	t.Setenv("TOFA_VAR_password", "changed")
	stdout, _ = run(t, ExitOK, "", "apply", planFile)
	wantContains(t, stdout, "Changes applied: 2.")
	wantContains(t, stdout, files+"/b")
	wantText(t, files+"/a", "hunter2")

	// It was applied: the state is no longer the same one.
	_, stderr := run(t, ExitError, "", "apply", planFile)
	wantContains(t, stderr, "the state changed since the plan was made")
	t.Chdir(filepath.Join(first, "web"))
	t.Setenv("TOFA_VAR_password", "hunter2")
	stdout, _ = run(t, ExitOK, "", "plan")
	wantContains(t, stdout, "No changes")
	// A plan without any change is applied too.
	run(t, ExitOK, "", "plan", "-out", planFile)
	stdout, _ = run(t, ExitOK, "", "apply", planFile)
	wantContains(t, stdout, "No changes")
}

func TestSavedPlanOfAMachineThatChanged(t *testing.T) {
	dir, path := managed(t)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	overwrite(t, path, "other\n")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "file.motd: create, and now update")
	wantContains(t, stderr, "make the plan again")
	wantText(t, path, "other\n")

	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	overwrite(t, path, "yet another\n")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "file.motd: update, but not from or to the same thing")
	wantText(t, path, "yet another\n")

	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantText(t, path, "hello\n")

	// What the plan did not have to change is no longer as declared.
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	overwrite(t, path, "drift\n")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "file.motd: no change, and now update")
}

func TestSavedPlanOfAProvider(t *testing.T) {
	path, objects := filepath.Join(t.TempDir(), "id"), t.TempDir()
	dir := configure(t, `host "me" { connection = "local" }
providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "`+objects+`" }
resource "test_thing" "a" { name = "a" }
resource "file" "id" {
  host    = host.me
  path    = "`+path+`"
  content = test_thing.a.id
}
output "id" { value = test_thing.a.id }
`)
	providertest.Link(t, dir)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	asJSON, _ := run(t, ExitOK, "", "show", "-json", planFile)
	wantContains(t, asJSON, `"unknown":["content"]`)
	if strings.Contains(asJSON, "secret of") {
		t.Errorf("got a secret in %s", asJSON)
	}
	rewrite(t, dir, "")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, `id = "id of a"`)
	wantText(t, path, "id of a")
}

// What a data source gives is read again: the plan is refused once it differs.
func TestSavedPlanOfADataSource(t *testing.T) {
	path, objects := filepath.Join(t.TempDir(), "id"), t.TempDir()
	made := func(id string) {
		overwrite(t, providertest.Path(objects, "a"), `{"name":"a","size":1,"id":"`+id+`","secret":"s","rule":[]}`)
	}
	made("first")
	dir := configure(t, `host "me" { connection = "local" }
providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "`+objects+`" }
data "test_thing" "a" { name = "a" }
resource "file" "id" {
  host    = host.me
  path    = "`+path+`"
  content = data.test_thing.a.id
}
`)
	providertest.Link(t, dir)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	made("second")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "file.id: create, but not from or to the same thing")
	made("first")
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantText(t, path, "first")
}

func TestSavedPlanInstallsItsProviders(t *testing.T) {
	server, _ := publish(t)
	dir := configure(t, `providers {
  test = { source = "`+server.Host()+`/org/test", version = "1.0.0" }
}
provider "test" { dir = "`+t.TempDir()+`" }
resource "test_thing" "a" { name = "a" }
`)
	run(t, ExitOK, "", "-chdir="+dir, "init")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	rewrite(t, dir, "")
	if err := os.Remove(filepath.Join(dir, ".tofa.lock.hcl")); err != nil {
		t.Fatal(err)
	}
	// Another computer has another cache.
	t.Setenv("TOFA_CACHE_DIR", t.TempDir())
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, strings.Join(strings.Fields(stderr), " "), "run tofa init")
	run(t, ExitError, "", "-chdir="+dir, "init", "-upgrade", "-plan="+planFile)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-plan="+planFile)
	wantContains(t, stdout, "/org/test 1.0.0: installed, signed by ")
	if _, err := os.Stat(filepath.Join(dir, ".tofa.lock.hcl")); err == nil {
		t.Error("the versions of the plan are now those of the configuration")
	}
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
}

func TestSavedPlanWithTheOutputsOfAnotherState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motd")
	network, web := neighbours(t, "output \"motd\" { value = \"first\" }\n",
		"remote_state \"network\" { source = \"../network\" }\n"+fmt.Sprintf("host \"me\" { connection = \"local\" }\n"+
			"resource \"file\" \"motd\" {\n  host = host.me\n  path = %q\n  content = remote_state.network.motd\n}\n", path))
	run(t, ExitOK, "", "-chdir="+network, "apply", "-auto-approve")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+web, "plan", "-out", planFile)
	rewrite(t, network, "output \"motd\" { value = \"second\" }\n")
	run(t, ExitOK, "", "-chdir="+network, "apply", "-auto-approve")
	run(t, ExitOK, "", "-chdir="+web, "apply", planFile)
	wantText(t, path, "first")
}

func TestSavedPlanMistakes(t *testing.T) {
	dir, _ := managed(t)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	run(t, ExitError, "", "-chdir="+dir, "apply", "-var", "a=b", planFile)
	run(t, ExitError, "", "show", "a", "b")

	main := filepath.Join(dir, "main.hcl")
	before, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan", "-out", main)
	wantContains(t, stderr, "is not replaced")
	wantText(t, main, string(before))
	_, stderr = run(t, ExitError, "", "apply", main)
	wantContains(t, stderr, "this is not a saved plan")

	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	sealed := filepath.Join(dir, ".tofa", "state.age")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan", "-out", sealed)
	wantContains(t, stderr, "is not a saved plan")

	elsewhere := t.TempDir()
	_, stderr = run(t, ExitError, "", "-chdir="+elsewhere, "apply", planFile)
	wantContains(t, stderr, "there is no configuration here")
	wantAbsent(t, filepath.Join(elsewhere, ".tofa"))
}

// TestSavedPlanInClear saves a plan next to a state in clear, without a key.
func TestSavedPlanInClear(t *testing.T) {
	key := ownKey(t)
	text := inClear + secretly(t)
	dir := configure(t, text)
	planFile := filepath.Join(t.TempDir(), "plan")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	wantContains(t, stdout, "The plan is saved, in clear as the state is: whoever can read the file reads its secrets.")
	content, err := os.ReadFile(planFile)
	if err != nil || !strings.Contains(string(content), "\n  \"clear\": true,\n") {
		t.Errorf("got %q (%v), want a plan that can be read", content, err)
	}
	if info, err := os.Stat(planFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v (%v), want a file for its owner only", info, err)
	}
	for _, args := range [][]string{{"show", planFile}, {"show", "-json", planFile}} {
		if stdout, _ = run(t, ExitOK, "", args...); strings.Contains(stdout, "hunter2") {
			t.Errorf("%v shows the secret", args)
		}
	}
	// Anyone can write such a file, with the directory of a state in clear: it only
	// counts where the command runs.
	for _, name := range []string{"dir", "home"} {
		replaceIn(t, planFile, `"`+name+`": "."`, `"`+name+`": "`+dir+`"`)
	}
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"apply", planFile}, {"init", "-plan=" + planFile}} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, "It is only applied from this directory: tofa -chdir="+dir)
	}
	wantAbsent(t, filepath.Join(dir, ".tofa"))
	t.Chdir(dir)
	// It is not for a configuration that encrypts.
	rewrite(t, dir, strings.TrimPrefix(text, inClear))
	for _, args := range [][]string{{"apply", planFile}, {"init", "-plan=" + planFile}} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, "does not have encrypted = false")
	}
	wantAbsent(t, filepath.Join(dir, ".tofa"))
	rewrite(t, dir, text)
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	run(t, ExitOK, "", "init", "-plan="+planFile)
	run(t, ExitOK, "", "apply", planFile)
	wantAbsent(t, key)
}

// TestSavedPlanTellsTheFormOfTheState reviews a plan that only writes the state in
// clear.
func TestSavedPlanTellsTheFormOfTheState(t *testing.T) {
	ownKey(t)
	text := secretly(t)
	dir := configure(t, text)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	rewrite(t, dir, inClear+text)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	stdout, _ := run(t, ExitOK, "", "show", planFile)
	wantContains(t, stdout, "will be written in clear")
	stdout, _ = run(t, ExitOK, "", "show", "-json", planFile)
	wantContains(t, stdout, `"state":"clear"`)
	t.Chdir(dir)
	run(t, ExitOK, "", "apply", planFile)
	wantAbsent(t, filepath.Join(dir, ".tofa", "state.age"))
}

// removable returns an applied configuration that manages two files, one of them
// secret, and their directory.
func removable(t *testing.T, more string) (dir, files string) {
	t.Helper()
	files = t.TempDir()
	dir = configure(t, fmt.Sprintf(`host "me" { connection = "local" }
variable "password" {
  type      = string
  default   = "hunter2"
  sensitive = true
}
resource "file" "a" {
  host    = host.me
  path    = "%[1]s/a"
  content = var.password
}
resource "file" "b" {
  host       = host.me
  path       = "%[1]s/b"
  content    = "hello\n"
  depends_on = [file.a]
  %[2]s
}
output "path" { value = file.b.path }
`, files, more))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	return dir, files
}

func TestSavedRemoval(t *testing.T) {
	dir, files := removable(t, "")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-destroy")
	wantContains(t, stdout, "Plan: 2 to delete.")
	planFile := filepath.Join(t.TempDir(), "plan")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan", "-destroy", "-out", planFile)
	wantText(t, files+"/b", "hello\n")
	shown, _ := run(t, ExitOK, "", "show", planFile)
	wantContains(t, shown, "Plan: 2 to delete.")
	if !strings.HasPrefix(stdout, shown) {
		t.Errorf("got %q, want the plan as it was shown, %q", shown, stdout)
	}
	asJSON, _ := run(t, ExitOK, "", "show", "-json", planFile)
	wantContains(t, asJSON, `"destroy":true`)
	sealed, err := os.ReadFile(planFile)
	if err != nil || strings.Contains(shown+asJSON+string(sealed), "hunter2") {
		t.Errorf("got the password, or %v", err)
	}
	planned, _ := run(t, ExitOK, "", "-chdir="+dir, "plan", "-json")
	if strings.Contains(planned, `"destroy"`) {
		t.Errorf("got %s, want no removal", planned)
	}

	// The configuration no longer has to be there.
	rewrite(t, dir, "")
	stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "Changes applied: 2.")
	if strings.Index(stdout, "file.b: delete done") > strings.Index(stdout, "file.a: delete done") {
		t.Errorf("got the wrong order in:\n%s", stdout)
	}
	wantAbsent(t, files+"/a")
	wantAbsent(t, files+"/b")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "the state changed since the plan was made")
}

// TestSavedRemovalOfWhatChanged keeps what is not what the plan showed.
func TestSavedRemovalOfWhatChanged(t *testing.T) {
	dir, files := removable(t, "")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-destroy", "-out", planFile)
	overwrite(t, files+"/b", "precious\n")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "file.b: delete, but not from or to the same thing")
	wantText(t, files+"/a", "hunter2")
	wantText(t, files+"/b", "precious\n")

	overwrite(t, files+"/b", "hello\n")
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	overwrite(t, filepath.Join(dir, "main.hcl"), strings.Replace(string(text), "hello", "bye", 1))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stderr, "the state changed since the plan was made")
	wantText(t, files+"/b", "bye\n")
}

func TestSavedRemovalOfAProtectedObject(t *testing.T) {
	dir, files := removable(t, "lifecycle { prevent_destroy = true }")
	planFile := filepath.Join(t.TempDir(), "plan")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan", "-destroy", "-out", planFile)
	wantContains(t, stderr, "prevent_destroy = true")
	wantAbsent(t, planFile)
	wantText(t, files+"/b", "hello\n")
}

func TestSavedRemovalOfAProvider(t *testing.T) {
	objects := t.TempDir()
	dir := configure(t, `providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "`+objects+`" }
resource "test_thing" "a" { name = "a" }
`)
	providertest.Link(t, dir)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-destroy", "-out", planFile)
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	wantContains(t, stdout, "test_thing.a: delete done")
	wantAbsent(t, providertest.Path(objects, "a"))
}

// TestShowSavedPlanOfSomeoneElse shows a plan in clear that was written by hand,
// with what would hide its changes on a terminal.
func TestShowSavedPlanOfSomeoneElse(t *testing.T) {
	ownKey(t)
	dir := configure(t, inClear+secretly(t))
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	content, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(content, &saved); err != nil {
		t.Fatal(err)
	}
	saved["text"] = json.RawMessage(`"Plan: 1 to create.\u001b[1A\u001b[2KNo changes.\u0007\n"`)
	if content, err = json.Marshal(saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planFile, content, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _ := run(t, ExitOK, "", "show", planFile)
	if stdout != "Plan: 1 to create.\uFFFD[1A\uFFFD[2KNo changes.\uFFFD\n" {
		t.Errorf("got %q, want no control character", stdout)
	}
}

// TestSavedPlanInClearOfARelativeDirectory has what plan advises work, for a plan that is only
// applied from the directory of its configuration.
func TestSavedPlanInClearOfARelativeDirectory(t *testing.T) {
	ownKey(t)
	dir := configure(t, inClear+secretly(t))
	planFile := filepath.Join(t.TempDir(), "plan")
	t.Chdir(filepath.Dir(dir))
	name := filepath.Base(dir)
	for _, given := range []string{name, dir} {
		stdout, _ := run(t, ExitOK, "", "-chdir="+given, "plan", "-out", planFile)
		wantContains(t, stdout, "Apply it with: tofa -chdir="+given+" apply "+planFile)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+name, "apply", planFile)
	wantContains(t, stdout, "Changes applied: 1.")
	t.Chdir(dir)
	stdout, _ = run(t, ExitOK, "", "plan", "-out", planFile)
	wantContains(t, stdout, "Apply it with: tofa apply "+planFile)
	run(t, ExitOK, "", "apply", planFile)
}

func replaceIn(t *testing.T, path, former, next string) {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(text), former) {
		t.Fatalf("got %q (%v), want %q in it", text, err, former)
	}
	overwrite(t, path, strings.ReplaceAll(string(text), former, next))
}
