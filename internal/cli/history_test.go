// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/state/statetest"
)

type shownHistory struct {
	Format  int           `json:"format"`
	Entries []state.Entry `json:"entries"`
}

// entriesOf returns the history of a directory, the last command first.
func entriesOf(t *testing.T, dir string, args ...string) []state.Entry {
	t.Helper()
	stdout, _ := run(t, ExitOK, "", append([]string{"-chdir=" + dir, "history", "-json", "-last", "500"}, args...)...)
	return decoded[shownHistory](t, stdout).Entries
}

// wantLast checks what the history tells of the last command.
func wantLast(t *testing.T, dir, want string) {
	t.Helper()
	entries := entriesOf(t, dir)
	if len(entries) == 0 {
		t.Fatal("the history is empty")
	}
	last := entries[0]
	got := last.Command + " " + string(last.Result)
	for _, change := range last.Changes {
		got += fmt.Sprintf("; %s %s %s", change.Address, change.Action, change.Result)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHistoryOfAnApply(t *testing.T) {
	server := statetest.New(t)
	for name, block := range map[string]string{"encrypted": "", "in clear": inClear, "bucket": stateBlock(server)} {
		t.Run(name, func(t *testing.T) {
			ownKey(t)
			files := t.TempDir()
			dir := configure(t, block+fmt.Sprintf(`variable "password" {
  type      = string
  sensitive = true
}
host "me" { connection = "local" }
resource "file" "a" {
  host    = host.me
  path    = "%[1]s/a"
  content = var.password
}
resource "file" "b" {
  host       = host.me
  path       = "%[1]s/missing/b"
  content    = var.password
  depends_on = [file.a]
}
resource "file" "c" {
  host       = host.me
  path       = "%[1]s/c"
  content    = "c"
  depends_on = [file.b]
}
output "a" { value = file.a.path }
`, files))
			stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history")
			wantContains(t, stdout, "The history is empty")
			t.Setenv(actorVariable, "deploy 12")
			run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve", "-var", "password=hunter2")
			wantLast(t, dir, "apply failed; file.a create done; file.b create failed; file.c create not made; output.a create not made")
			t.Setenv(actorVariable, "")
			if err := os.Mkdir(filepath.Join(files, "missing"), 0o700); err != nil {
				t.Fatal(err)
			}
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-var", "password=hunter2")
			wantLast(t, dir, "apply done; file.b create done; file.c create done; output.a create done")

			// Nothing is told when nothing changes.
			run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-var", "password=hunter2")
			run(t, ExitOK, "", "-chdir="+dir, "plan", "-var", "password=other")
			run(t, ExitError, "no\n", "-chdir="+dir, "apply", "-var", "password=other")
			run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve", "-var", "password=hunter2")
			entries := entriesOf(t, dir)
			if len(entries) != 3 || entries[0].Command != "destroy" || entries[0].Number != 3 {
				t.Fatalf("got %+v, want three commands", entries)
			}
			first := entries[2]
			if first.Actor != "deploy 12" || first.Account != state.Account() || time.Since(first.StartedAt) > time.Minute || first.EndedAt.Before(first.StartedAt) {
				t.Errorf("got %+v, want who and when", first)
			}
			for i, one := range entries[:2] {
				if one.SerialBefore != entries[i+1].Serial {
					t.Errorf("the state is %d before the command %d, and was %d", one.SerialBefore, one.Number, entries[i+1].Serial)
				}
			}
			stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "history")
			wantContains(t, stdout, "  by deploy 12 ("+state.Account()+")\n")
			wantContains(t, stdout, "  file.b on me: create, failed\n")
			asJSON, _ := run(t, ExitOK, "", "-chdir="+dir, "history", "-json")
			wantNo(t, stdout+asJSON, "hunter2", "missing", "no such file", "Note:")
		})
	}
}

// TestHistoryOfTheCommands goes through those that change the state otherwise.
func TestHistoryOfTheCommands(t *testing.T) {
	dir, files := several(t, "")
	overwrite(t, filepath.Join(files, "a"), "found")
	kept := filepath.Join(t.TempDir(), "state.age")
	text, _ := run(t, ExitOK, "", "-chdir="+dir, "state", "pull")
	overwrite(t, kept, text)
	existing(t, files, "hunter3")
	for _, one := range []struct {
		args []string
		want string
	}{
		{[]string{"-chdir=" + dir, "refresh"}, `refresh done; file.many["a"] refresh done`},
		{[]string{"-chdir=" + dir, "apply", "-auto-approve"}, `apply done; file.many["a"] update done`},
		{[]string{"-chdir=" + dir, "state", "mv", "file.secret", "file.other"}, "state mv done; file.other rename done"},
		{[]string{"-chdir=" + dir, "taint", "file.other"}, "taint done; file.other taint done"},
		{[]string{"-chdir=" + dir, "untaint", "file.other"}, "untaint done; file.other untaint done"},
		{[]string{"-chdir=" + dir, "state", "replace-provider", "-auto-approve", "test", "best"}, "state replace-provider done; test_thing.a refresh done"},
		{[]string{"-chdir=" + dir, "state", "rm", "file.other"}, "state rm done; file.other forget done"},
		{[]string{"-chdir=" + dir, "state", "push", "-force", kept}, `state push done; file.many["a"] refresh done; file.secret adopt done; test_thing.a refresh done`},
		{[]string{"-chdir=" + dir, "state", "rm", "test_thing.a"}, "state rm done; test_thing.a forget done"},
		{[]string{"-chdir=" + dir, "import", "test_thing.a", "hunter3"}, "import done; test_thing.a import done"},
	} {
		before := len(entriesOf(t, dir))
		run(t, ExitOK, "", one.args...)
		wantLast(t, dir, one.want)
		if after := len(entriesOf(t, dir)); after != before+1 {
			t.Errorf("%v: got %d entries more, want one", one.args, after-before)
		}
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history")
	wantContains(t, stdout, "file.other on me: rename from file.secret, done")
	wantNo(t, stdout, "hunter2", "hunter3", files)

	// What changes nothing tells nothing.
	before := len(entriesOf(t, dir))
	run(t, ExitOK, "", "-chdir="+dir, "state", "mv", "-dry-run", "file.secret", "file.other")
	run(t, ExitError, "", "-chdir="+dir, "state", "rm", "file.unknown")
	run(t, ExitError, "", "-chdir="+dir, "import", "test_thing.a", "hunter3")
	run(t, ExitOK, "", "-chdir="+dir, "plan")
	if after := len(entriesOf(t, dir)); after != before {
		t.Errorf("got %d entries more, want none", after-before)
	}
}

func TestHistoryOfARun(t *testing.T) {
	dir := configure(t, "host \"me\" { connection = \"local\" }\naction \"command\" \"a\" {\n  host    = host.me\n  command = \"echo hunter2 >&2; exit 3\"\n}\n")
	run(t, ExitError, "", "-chdir="+dir, "run", "action.command.a", "-auto-approve")
	wantLast(t, dir, "run failed; action.command.a run failed")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history", "-json")
	wantNo(t, stdout, "hunter2")
}

func TestHistoryOfAMigration(t *testing.T) {
	server := statetest.New(t)
	dir, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	text, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, stateBlock(server)+string(text))
	run(t, ExitOK, "", "-chdir="+dir, "init", "-migrate-state")
	wantLast(t, dir, "init -migrate-state done")
	if entries := entriesOf(t, dir); len(entries) != 2 || entries[1].Command != "apply" {
		t.Errorf("got %+v, want the first command too", entries)
	}
}

func TestHistoryOfAStack(t *testing.T) {
	parent, _ := environments(t, func(string) string { return "" })
	prod := filepath.Join(parent, "prod")
	repository(t, parent, "ref: refs/heads/main\n", map[string]string{"refs/heads/main": commitA + "\n"})
	run(t, ExitOK, "", "-chdir="+prod, "apply", "-auto-approve")
	_, stderr := run(t, ExitError, "", "-chdir="+prod, "history")
	wantContains(t, stderr, "name one of its units with -unit")
	for _, unit := range []string{"network", "web"} {
		entries := entriesOf(t, prod, "-unit", unit)
		if len(entries) != 1 || len(entries[0].Changes) != 3 || entries[0].Commit != commitA {
			t.Errorf("unit.%s: got %+v, want its own changes", unit, entries)
		}
	}
}

// TestHistoryOfASavedPlan keeps the commit that the plan was made from, not the one that is
// there when it is applied.
func TestHistoryOfASavedPlan(t *testing.T) {
	dir, _ := managed(t)
	repository(t, dir, commitA+"\n", nil)
	planFile := filepath.Join(t.TempDir(), "plan")
	run(t, ExitOK, "", "-chdir="+dir, "plan", "-out", planFile)
	overwrite(t, filepath.Join(dir, ".git", "HEAD"), commitB+"\n")
	run(t, ExitOK, "", "-chdir="+dir, "apply", planFile)
	last := entriesOf(t, dir)[0]
	if last.Commit != commitA || last.PlannedAt.IsZero() || last.PlannedAt.After(last.StartedAt) {
		t.Errorf("got %+v, want the commit and the date of the plan", last)
	}
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history")
	wantContains(t, stdout, "  commit "+commitA+"\n  plan saved on ")
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	if last := entriesOf(t, dir)[0]; last.Commit != commitB || !last.PlannedAt.IsZero() {
		t.Errorf("got %+v, want the commit that is there", last)
	}
}

func TestHistoryTellsWhatItMisses(t *testing.T) {
	ownKey(t)
	dir, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	// An older version changes the state and tells nothing.
	saved, _, err := store(source{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := saved.Lock()
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := saved.Read()
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Write(recorded); err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history")
	if !regexp.MustCompile(`Note: the state went from \d+ to \d+ without the history`).MatchString(stdout) {
		t.Errorf("got %q, want what is missing", stdout)
	}

	overwrite(t, filepath.Join(dir, ".tofa", "history", "00000009-AAAAAAAA.age"), "damaged")
	stdout, stderr := run(t, ExitError, "", "-chdir="+dir, "history")
	wantContains(t, stdout, "destroy: done")
	wantContains(t, stderr, "00000009-AAAAAAAA.age")
}

func TestActorIsOneLine(t *testing.T) {
	dir, path := managed(t)
	for _, actor := range []string{"a\nb", "a\x1b[31m", strings.Repeat("é", longestActor+1)} {
		t.Setenv(actorVariable, actor)
		for _, args := range [][]string{{"-chdir=" + dir, "apply", "-auto-approve"}, {"-chdir=" + dir, "state", "rm", "file.motd"}, {"-chdir=" + dir, "init", "-migrate-state"}} {
			_, stderr := run(t, ExitError, "", args...)
			wantContains(t, stderr, "TOFA_ACTOR names who runs the command")
		}
	}
	wantAbsent(t, path)
	t.Setenv(actorVariable, strings.Repeat("é", longestActor))
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
}

func TestHistoryOptions(t *testing.T) {
	dir, _ := managed(t)
	for _, args := range [][]string{{"-last", "0"}, {"-last", "x"}, {"-var", "a=b"}, {dir, "b"}} {
		run(t, ExitError, "", append([]string{"history"}, args...)...)
	}
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	run(t, ExitOK, "", "-chdir="+dir, "destroy", "-auto-approve")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history", "-last", "1")
	wantContains(t, stdout, "destroy: done")
	wantNo(t, stdout, "apply")
}

const (
	commitA = "0123456789abcdef0123456789abcdef01234567"
	commitB = "89abcdef0123456789abcdef0123456789abcdef"
)

// repository makes a directory the working tree of a repository of git.
func repository(t *testing.T, dir, head string, files map[string]string) {
	t.Helper()
	all := map[string]string{"HEAD": head}
	maps.Copy(all, files)
	for name, text := range all {
		path := filepath.Join(dir, ".git", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		overwrite(t, path, text)
	}
}

func TestCommitOf(t *testing.T) {
	const branch = "ref: refs/heads/feat/a\n"
	tests := map[string]struct {
		head  string
		files map[string]string
		want  string
	}{
		"branch":            {branch, map[string]string{"refs/heads/feat/a": commitA + "\n", "packed-refs": commitB + " refs/heads/feat/a\n"}, commitA},
		"packed branch":     {branch, map[string]string{"packed-refs": "# pack-refs with: peeled\n" + commitB + " refs/heads/feat\n" + commitA + " refs/heads/feat/a\n^" + commitB + "\n"}, commitA},
		"detached":          {commitA + "\n", nil, commitA},
		"sha256":            {strings.Repeat("ab", 32), nil, strings.Repeat("ab", 32)},
		"no commit yet":     {branch, nil, ""},
		"outside":           {"ref: refs/../../secret\n", map[string]string{"../secret": commitA}, ""},
		"not a reference":   {"ref: secret\n", map[string]string{"secret": commitA}, ""},
		"something else":    {"hunter2\n", nil, ""},
		"branch of a value": {branch, map[string]string{"refs/heads/feat/a": "hunter2\n"}, ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			repository(t, dir, test.head, test.files)
			inside := filepath.Join(dir, "live", "prod")
			if err := os.MkdirAll(inside, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, from := range []string{dir, inside} {
				if got := commitOf(from); got != test.want {
					t.Errorf("got %q, want %q", got, test.want)
				}
			}
		})
	}

	dir := t.TempDir()
	repository(t, dir, branch, map[string]string{
		"refs/heads/main":          commitB,
		"packed-refs":              commitA + " refs/heads/other\n",
		"worktrees/w/HEAD":         "ref: refs/heads/main\n",
		"worktrees/w/commondir":    "../..\n",
		"worktrees/x/HEAD":         "ref: refs/heads/other\n",
		"worktrees/x/commondir":    filepath.Join(dir, ".git") + "\n",
		"worktrees/broken/unknown": "",
	})
	for name, want := range map[string]string{"w": commitB, "x": commitA, "broken": ""} {
		tree := t.TempDir()
		overwrite(t, filepath.Join(tree, ".git"), "gitdir: "+filepath.Join(dir, ".git", "worktrees", name)+"\n")
		if got := commitOf(tree); got != want {
			t.Errorf("worktree %s: got %q, want %q", name, got, want)
		}
	}
	// Reading a pipe would never end.
	pipe := t.TempDir()
	repository(t, pipe, branch, nil)
	if err := os.MkdirAll(filepath.Join(pipe, ".git", "refs", "heads", "feat"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("mkfifo", filepath.Join(pipe, ".git", "refs", "heads", "feat", "a")).Run(); err != nil {
		t.Fatal(err)
	}
	if got := commitOf(pipe); got != "" {
		t.Errorf("got %q from a pipe", got)
	}
	if got := commitOf(t.TempDir()); got != "" && !slices.Contains([]int{40, 64}, len(got)) {
		t.Errorf("got %q out of a repository", got)
	}
}

// TestHistoryOfAProvider names the objects, and nothing that they have.
func TestHistoryOfAProvider(t *testing.T) {
	objects := t.TempDir()
	dir := configure(t, testProvider+"resource \"test_thing\" \"a\" {\n  name = \"hunter2\"\n  size = 1\n}\n")
	providertest.Link(t, dir)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve", "-var", "dir="+objects)
	wantLast(t, dir, "apply done; test_thing.a create done")
	stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "history", "-json")
	wantNo(t, stdout, "hunter2", objects)
}
