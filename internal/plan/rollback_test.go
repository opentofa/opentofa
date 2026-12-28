// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/transport"
)

// TestMain is also the guard that the tests start: it is this same program.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--guard" {
		if err := agent.Guard(os.Args[2]); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// far is a lab with a remote machine, whose file /conf is protected. The
// second connection to the machine fails when cut is set.
type far struct {
	*lab
	root string
	cut  bool
}

func newFar(t *testing.T) *far {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	l := &far{lab: newLab(t), root: t.TempDir()}
	l.remotes["far"] = l.root
	return l
}

const farHost = "host \"far\" { address = \"far\" }\n"

func (l *far) conf(content, more string) string {
	return "resource \"file\" \"conf\" {\n  host = host.far\n  privileged = true\n  path = \"/conf\"\n  content = \"" + content + "\"\n" + more + "}\n"
}

func (l *far) wantConf(want string) {
	l.Helper()
	if got, err := os.ReadFile(filepath.Join(l.root, "conf")); err != nil || string(got) != want {
		l.Errorf("got %q (%v), want %q", got, err, want)
	}
}

// within plans, with a short time to reach the machine again.
func (l *far) within(seconds int, resources ...string) *Plan {
	l.Helper()
	plan, diags := l.plan(append([]string{farHost}, resources...)...)
	if diags.HasErrors() {
		l.Fatal(diags)
	}
	for _, change := range plan.Changes {
		if change.rollback > 0 {
			change.rollback = seconds
		}
	}
	plan.machines.patience = 0
	reach := plan.machines.connect
	plan.machines.connect = func(host transport.Host) (transport.Machine, error) {
		if !host.Fresh {
			l.Error("the same connection was used")
		}
		if l.cut {
			return nil, errors.New("connection refused")
		}
		return reach(host)
	}
	return plan
}

func TestRollbackOfAResource(t *testing.T) {
	l := newFar(t)
	const rollback = "rollback = 60\n"
	plan := l.within(20, l.conf("one", rollback))
	l.wantShown(plan, "undone if the machine cannot be reached again within 20 seconds")
	l.apply(plan)
	l.wantConf("one")

	l.cut = true
	plan = l.within(1, l.conf("two", rollback))
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "no new connection to the machine in 1 seconds: connection refused") {
		t.Errorf("got %v, want the machine to be lost", err)
	}
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(50 * time.Millisecond) {
		if left, err := os.ReadDir(os.Getenv("TMPDIR")); err == nil && len(left) == 0 {
			break
		}
	}
	l.wantConf("one")
	// The state did not change either.
	l.cut = false
	if plan = l.within(20, l.conf("one", rollback)); !plan.Empty() {
		t.Error("the state has the change that was undone")
	}
}

func TestRollbackOfAnAction(t *testing.T) {
	l := newFar(t)
	l.apply(l.within(0, l.conf("one", "")))
	// An action always fails here: the machine has another root directory.
	action := "action \"command\" \"reload\" {\n  host = host.far\n  privileged = true\n  rollback = 60\n  triggered_by = [file.conf]\n  command = \"true\"\n}\n"
	err := l.try(l.within(20, l.conf("two", ""), action))
	if err == nil || !strings.Contains(err.Error(), "only runs on a running system") {
		t.Errorf("got %v, want the action to fail", err)
	}
	l.wantConf("one")
	// It is still to do.
	plan := l.within(20, l.conf("two", ""), action)
	l.wantShown(plan, "file.conf on far: update", "action.command.reload on far: run")
}

func TestRollbackRefusals(t *testing.T) {
	l := newLab(t)
	for text, want := range map[string]string{
		l.file("a", "a", "", "privileged = true\nrollback = 60"):                                                                "not reached over SSH",
		farHost + "resource \"package\" \"a\" {\n  host = host.far\n  name = \"aa\"\n  privileged = true\n  rollback = 60\n}\n": "cannot be put back",
	} {
		if diags := Check(l.load(text)); !strings.Contains(diags.Error(), want) {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
}
