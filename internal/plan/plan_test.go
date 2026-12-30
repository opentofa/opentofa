// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// lab is a configuration and the directory of the files it manages.
type lab struct {
	*testing.T
	configuration string
	files         string
	store         *state.Store
	// remotes holds the root directory of each remote machine, by address.
	remotes map[string]string
	// wrap changes how the remote machines behave.
	wrap func(transport.Machine) transport.Machine
	// dial replaces what connects to the remote machines, nil for nothing.
	dial func(transport.Host) (transport.Machine, error)
}

// connect returns a machine whose files are in the root directory of its
// address, or the local one.
func (l *lab) connect(host transport.Host) (transport.Machine, error) {
	if host.Local {
		return transport.Connector{}.Connect(host)
	}
	if l.dial != nil {
		return l.dial(host)
	}
	root, ok := l.remotes[host.Address]
	if !ok {
		return nil, &transport.Unreachable{Err: errors.New("no route to host")}
	}
	if l.wrap != nil {
		return l.wrap(&agent.Server{Root: root}), nil
	}
	return &agent.Server{Root: root}, nil
}

func newLab(t *testing.T) *lab {
	t.Helper()
	dir := t.TempDir()
	return &lab{T: t, configuration: dir, files: t.TempDir(), store: state.NewStore(dir, filepath.Join(dir, "key.txt")), remotes: map[string]string{}}
}

func (l *lab) path(name string) string { return filepath.Join(l.files, name) }

func (l *lab) check(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

// file declares a file resource; more holds other arguments.
func (l *lab) file(address, name, content, more string) string {
	return fmt.Sprintf("resource \"file\" %q {\n  host = host.me\n  path = %q\n  content = %q\n  %s\n}\n",
		address, l.path(name), content, more)
}

// load writes and reads a configuration that has the local host.
func (l *lab) load(resources ...string) *config.Config {
	l.Helper()
	text := "host \"me\" { connection = \"local\" }\n" + strings.Join(resources, "")
	l.check(os.WriteFile(filepath.Join(l.configuration, "main.hcl"), []byte(text), 0o600))
	configuration, diags := config.Load(l.configuration, nil, nil)
	if diags.HasErrors() {
		l.Fatal(diags)
	}
	return configuration
}

func (l *lab) plan(resources ...string) (*Plan, hcl.Diagnostics) {
	l.Helper()
	plan, diags := New(l.load(resources...), l.store, l.connect)
	if plan != nil {
		l.Cleanup(func() { l.check(plan.Close()) })
	}
	return plan, diags
}

// want plans the resources and checks the actions, as "address: action".
func (l *lab) want(want []string, resources ...string) *Plan {
	l.Helper()
	plan, diags := l.plan(resources...)
	if diags.HasErrors() {
		l.Fatal(diags)
	}
	var got []string
	for _, change := range plan.Changes {
		if change.Action != None {
			got = append(got, change.Address+": "+string(change.Action))
		}
	}
	if !slices.Equal(got, want) {
		l.Fatalf("plan: got %q, want %q", got, want)
	}
	if plan.Empty() != (len(want) == 0) {
		l.Errorf("empty: got %v with %d changes", plan.Empty(), len(want))
	}
	return plan
}

func (l *lab) apply(plan *Plan) {
	l.Helper()
	l.check(l.try(plan))
}

func (l *lab) try(plan *Plan) error {
	l.Helper()
	unlock, err := l.store.Lock()
	l.check(err)
	return errors.Join(plan.Apply(func(*Change) {}), unlock())
}

// overwrite writes the file a outside of tofa.
func (l *lab) overwrite(content string) {
	l.Helper()
	l.check(os.WriteFile(l.path("a"), []byte(content), 0o644))
}

func (l *lab) wantFile(name, want string) {
	l.Helper()
	got, err := os.ReadFile(l.path(name))
	l.check(err)
	if string(got) != want {
		l.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func (l *lab) wantNoFile(name string) {
	l.Helper()
	if _, err := os.Lstat(l.path(name)); !errors.Is(err, os.ErrNotExist) {
		l.Errorf("%s: got %v, want no file", name, err)
	}
}

func (l *lab) wantShown(plan *Plan, want ...string) {
	l.Helper()
	var text strings.Builder
	l.check(plan.Show(&text))
	for _, part := range want {
		if !strings.Contains(text.String(), part) {
			l.Errorf("got:\n%s\nwant %q in it", text.String(), part)
		}
	}
}

func TestLifecycle(t *testing.T) {
	l := newLab(t)
	plan := l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ""))
	l.wantShown(plan, "file.a on me: create", "+one", "mode: 0644", "Plan: 1 to create.")
	l.wantNoFile("a")
	if _, err := os.Stat(filepath.Join(l.configuration, state.Directory)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a plan created the state: %v", err)
	}

	l.apply(plan)
	l.wantFile("a", "one\n")
	l.wantShown(l.want(nil, l.file("a", "a", "one\n", "")), "No changes")

	plan = l.want([]string{"file.a: update"}, l.file("a", "a", "two\n", `mode = "0600"`))
	l.wantShown(plan, "mode: 0644 -> 0600", "-one", "+two")
	l.apply(plan)
	l.wantFile("a", "two\n")

	plan = l.want([]string{"file.a: delete"})
	l.wantShown(plan, l.path("a")+" will be deleted")
	l.apply(plan)
	l.wantNoFile("a")
	l.want(nil)
}

func TestDrift(t *testing.T) {
	l := newLab(t)
	declared := l.file("a", "a", "one\n", "")
	l.apply(l.want([]string{"file.a: create"}, declared))

	l.overwrite("edited\n")
	plan := l.want([]string{"file.a: update"}, declared)
	l.wantShown(plan, "drift: changed outside of tofa", "sha256: ", "-edited", "+one")

	// The declaration changed too: both differences are shown.
	plan = l.want([]string{"file.a: update"}, l.file("a", "a", "two\n", ""))
	l.wantShown(plan, "--- applied", "+edited", "--- found", "+two")

	l.check(os.Remove(l.path("a")))
	plan = l.want([]string{"file.a: create"}, declared)
	l.wantShown(plan, "drift: deleted outside of tofa")
	l.apply(plan)
	l.wantFile("a", "one\n")

	l.overwrite("edited\n")
	l.wantShown(l.want([]string{"file.a: delete"}), "drift: changed", "+edited")
	l.check(os.Remove(l.path("a")))
	l.apply(l.want([]string{"file.a: forget"}))
	l.want(nil)
}

func TestExistingFile(t *testing.T) {
	l := newLab(t)
	l.overwrite("one\n")
	l.wantShown(l.want([]string{"file.a: update"}, l.file("a", "a", "two\n", "")), "already exists: it will be overwritten")
	l.apply(l.want([]string{"file.a: adopt"}, l.file("a", "a", "one\n", "")))
	l.want(nil, l.file("a", "a", "one\n", ""))
}

func TestReplace(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "old", "one\n", "")))
	plan := l.want([]string{"file.a: replace"}, l.file("a", "new", "one\n", ""))
	l.wantShown(plan, l.path("old")+" on me will be deleted", l.path("new"))
	l.apply(plan)
	l.wantNoFile("old")
	l.wantFile("new", "one\n")
}

func TestRenamedResourceKeepsFile(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", "")))
	l.apply(l.want([]string{"file.b: rename"}, l.file("b", "a", "one\n", "")))
	l.wantFile("a", "one\n")
	l.want(nil, l.file("b", "a", "one\n", ""))
}

func TestSwappedPaths(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create", "file.b: create"}, l.file("a", "1", "a\n", ""), l.file("b", "2", "b\n", "")))
	swapped := []string{l.file("a", "2", "a\n", ""), l.file("b", "1", "b\n", "")}
	plan := l.want([]string{"file.a: replace", "file.b: replace"}, swapped...)
	for _, change := range plan.Changes {
		if change.Drifted {
			t.Errorf("%s: got a drift", change.Address)
		}
	}
	l.apply(plan)
	l.wantFile("2", "a\n")
	l.wantFile("1", "b\n")
	l.want(nil, swapped...)
}

func TestRemovalOrder(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.b: create", "file.a: create"},
		l.file("a", "a", "", "depends_on = [file.b]"), l.file("b", "b", "", "")))
	l.want([]string{"file.a: delete", "file.b: delete"})
}

func TestApplyRefusesUnplannedChange(t *testing.T) {
	l := newLab(t)
	plan := l.want([]string{"file.a: create"}, l.file("a", "a", "one\n", ""))
	l.overwrite("someone else\n")
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "plan again") {
		t.Errorf("got %v, want a refusal", err)
	}
	l.wantFile("a", "someone else\n")
}

func TestApplyKeepsWhatWasDone(t *testing.T) {
	l := newLab(t)
	resources := []string{l.file("a", "a", "one\n", ""), l.file("b", "missing/b", "two\n", "")}
	if err := l.try(l.want([]string{"file.a: create", "file.b: create"}, resources...)); err == nil || !strings.HasPrefix(err.Error(), "file.b: ") {
		t.Fatalf("got %v, want the failure of file.b", err)
	}
	l.want([]string{"file.b: create"}, resources...)
}

func TestContentsAreKept(t *testing.T) {
	l := newLab(t)
	for i := range state.MaxVersions + 3 {
		plan, diags := l.plan(l.file("a", "a", fmt.Sprint(i), ""))
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		l.apply(plan)
	}
	current, err := l.store.Read()
	l.check(err)
	versions := current.Resources["file.a"].Versions
	if len(versions) != state.MaxVersions {
		t.Fatalf("got %d versions, want %d", len(versions), state.MaxVersions)
	}
	oldest, err := l.store.Content(versions[len(versions)-1].SHA256)
	l.check(err)
	if string(oldest) != "3" {
		t.Errorf("oldest: got %q, want 3", oldest)
	}
	contents, err := os.ReadDir(filepath.Join(l.configuration, state.Directory, "contents"))
	l.check(err)
	if len(contents) != state.MaxVersions {
		t.Errorf("got %d contents, want %d", len(contents), state.MaxVersions)
	}
}

func TestPlanErrors(t *testing.T) {
	l := newLab(t)
	l.check(os.Mkdir(l.path("dir"), 0o755))
	const remote = "host \"web\" { address = \"10.0.0.1\" }\nresource \"file\" \"r\" {\n  host = host.web\n  path = \"/a\"\n  content = \"\"\n}\n"
	tests := []struct {
		name      string
		resources []string
		want      string
	}{
		{"same path", []string{l.file("a", "a", "", ""), l.file("b", "a", "", "")}, "file.a already manages"},
		{"unknown value", []string{"variable \"v\" {}\n", strings.Replace(l.file("a", "a", "X", ""), `"X"`, "var.v", 1)}, "has no value"},
		{"remote host", []string{remote}, "cannot reach 10.0.0.1: no route to host"},
		{"directory", []string{l.file("a", "dir", "", "")}, "not a regular file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diags := l.plan(tt.resources...)
			if len(diags) != 1 || !strings.Contains(diags[0].Detail, tt.want) {
				t.Errorf("got %v, want %q", diags, tt.want)
			}
		})
	}
}

func TestShowHidesTerminalSequences(t *testing.T) {
	l := newLab(t)
	l.overwrite("\x1b[2Jcleared\n")
	var text strings.Builder
	l.check(l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", "")).Show(&text))
	if strings.ContainsRune(text.String(), '\x1b') || !strings.Contains(text.String(), "cleared") {
		t.Errorf("got %q", text.String())
	}
}

func TestShowBinaryContent(t *testing.T) {
	l := newLab(t)
	l.overwrite("\xff\xfe\x00")
	l.wantShown(l.want([]string{"file.a: update"}, l.file("a", "a", "one\n", "")), "3 bytes -> 4 bytes")
}
