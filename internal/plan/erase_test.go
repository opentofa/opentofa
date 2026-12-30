// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

const diskName = "/dev/disk/by-id/one"

// diskMachine has one disk, that it reads and prepares as an agent does.
type diskMachine struct {
	transport.Machine
	disk *fakeDisk
}

// fakeDisk holds something, nothing when it is empty, and has a table once it was
// prepared. The fingerprint of its content is the content.
type fakeDisk struct {
	content, table, root string
	writes               int
	// after is called when another resource was written.
	after func()
}

func (m diskMachine) Do(request agent.Request) (*resource.Object, error) {
	d := m.disk
	if request.Type != "disk" {
		object, err := m.Machine.Do(request)
		if request.Operation == agent.Write && d.after != nil {
			d.after()
		}
		return object, err
	}
	erase := ""
	if request.Object != nil {
		erase = request.Object.Options["erase"]
	}
	known := map[string]string{"table_uuid": d.table, "root_uuid": d.root}
	switch {
	case request.Operation == agent.Read && d.table != "" && request.Known["table_uuid"] == d.table:
		attributes := map[string]string{"device": request.Key, "prepared": "true"}
		maps.Copy(attributes, known)
		return &resource.Object{Attributes: attributes}, nil
	case d.content != "" && erase != fingerprintOf(d.content):
		return nil, errors.New("the disk is refused: it is not empty")
	case request.Operation == agent.Write:
		d.writes++
		d.content, d.table, d.root = "installed", "table", "root"
		return &resource.Object{Attributes: map[string]string{"table_uuid": d.table, "root_uuid": d.root}}, nil
	case d.content == "":
		return nil, nil
	}
	return &resource.Object{Attributes: map[string]string{"device": request.Key, "prepared": "false", resource.Erases: d.content, "fingerprint": erase}}, nil
}

// fingerprintOf returns 32 digits that depend on the length of a content.
func fingerprintOf(content string) string {
	return strings.Repeat(string("0123456789abcdef"[len(content)%16]), 32)
}

func newDiskLab(t *testing.T, content string) (*lab, *fakeDisk) {
	t.Helper()
	l, d := newLab(t), &fakeDisk{content: content}
	l.remotes["vm"] = t.TempDir()
	l.wrap = func(machine transport.Machine) transport.Machine { return diskMachine{machine, d} }
	return l, d
}

func disk(erase, more string) string {
	if erase != "" {
		more = "erase = \"" + erase + "\"\n" + more
	}
	return "host \"vm\" { address = \"vm\" }\nresource \"disk\" \"system\" {\n  host = host.vm\n  device = \"" + diskName + "\"\n  " + more + "\n}\n"
}

func TestDiskIsPreparedThenRecognised(t *testing.T) {
	l, d := newDiskLab(t, "")
	l.apply(l.want([]string{"disk.system: create"}, disk("", "")))
	l.want(nil, disk("", ""))
	recorded, err := l.store.Read()
	l.check(err)
	if got := recorded.Resources["disk.system"].Attributes; got["table_uuid"] != "table" || got["root_uuid"] != "root" {
		t.Errorf("got %v, want the identifiers in the state", got)
	}
	// Other sizes, or a difference on the disk, change nothing there.
	l.apply(l.want([]string{"disk.system: refresh"}, disk("", `root_size = "8G"`)))
	d.root = "another"
	plan := l.want([]string{"disk.system: refresh"}, disk("", `root_size = "8G"`))
	l.wantShown(plan, "root_uuid: root -> another", "only the state changes")
	l.apply(plan)
	l.want(nil, disk("", `root_size = "8G"`))
	l.apply(l.want([]string{"disk.moved: rename"}, strings.Replace(disk("", `root_size = "8G"`), `"system"`, `"moved"`, 1)))
	l.apply(l.want([]string{"disk.moved: forget"}, "host \"vm\" { address = \"vm\" }\n"))
	if d.writes != 1 || d.content != "installed" {
		t.Errorf("got %d writes and %q, want the disk as it was made", d.writes, d.content)
	}
	// Without its identifiers, it is a disk like any other.
	if _, diags := l.plan(disk("", "")); !strings.Contains(diags.Error(), "is not empty") {
		t.Errorf("got %v, want an error", diags)
	}
}

func TestPlanShowsWhatItErases(t *testing.T) {
	l, d := newDiskLab(t, `10G, ext4 "photos"`)
	if _, diags := l.plan(disk("", "")); !strings.Contains(diags.Error(), "is not empty") {
		t.Fatalf("got %v, want an error", diags)
	}
	agreed := disk(fingerprintOf(d.content), "")
	plan := l.want([]string{"disk.system: update"}, agreed)
	l.wantShown(plan, "\n  ERASES "+diskName+` (10G, ext4 "photos")`+"\n", "Plan: 1 to update, and ERASES what these hold: disk.system.\n")
	text, err := plan.Describe()
	l.check(err)
	if !strings.Contains(string(text), `"erases":"10G, ext4 \"photos\""`) {
		t.Errorf("got %s, want what is erased", text)
	}
	l.apply(plan)
	if d.writes != 1 {
		t.Errorf("got %d writes", d.writes)
	}
	plan = l.want(nil, agreed)
	var shown strings.Builder
	l.check(plan.Show(&shown))
	if strings.Contains(shown.String(), "ERASES") {
		t.Errorf("got %s, want nothing erased", shown.String())
	}
}

func TestDiskThatChangesAfterThePlan(t *testing.T) {
	for name, before := range map[string]string{"was empty": "", "had something else": "1234"} {
		t.Run(name, func(t *testing.T) {
			l, d := newDiskLab(t, before)
			// It has the agreed fingerprint, but it is not what the plan showed.
			agreed := disk(fingerprintOf("1234"), "")
			plan, diags := l.plan(agreed)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			saved, err := plan.Save(l.configuration, "", nil)
			l.check(err)
			d.content = "5678"
			if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
				t.Errorf("got %v, want an error", err)
			}
			again, diags := l.plan(agreed)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if err := saved.Check(again); !errors.Is(err, ErrStale) {
				t.Errorf("got %v, want the saved plan to be refused", err)
			}
			if d.writes != 0 {
				t.Error("the disk was written")
			}
		})
	}
}

func TestDiskThatChangesWithWhatItDependsOn(t *testing.T) {
	l, d := newDiskLab(t, "")
	d.after = func() { d.content = "5678" }
	first := "resource \"file\" \"first\" {\n  host = host.vm\n  path = \"/first\"\n  content = \"a\"\n}\n"
	plan := l.want([]string{"file.first: create", "disk.system: create"}, first, disk(fingerprintOf("5678"), "depends_on = [file.first]"))
	if err := l.try(plan); err == nil || !strings.Contains(err.Error(), "changed since the plan was made") {
		t.Errorf("got %v, want an error", err)
	}
	if d.writes != 0 {
		t.Error("the disk was written")
	}
}

func TestDiskSettingsThatProtectNothingAway(t *testing.T) {
	l, d := newDiskLab(t, "1234")
	agreed := fingerprintOf("1234")
	for more, want := range map[string]string{
		"create_only = true":                           "it has no create_only",
		"privileged = true\nrollback = 60":             "it has no rollback",
		"lifecycle {\n    prevent_destroy = true\n  }": "disk.system would erase " + diskName + " (1234)",
	} {
		if _, diags := l.plan(disk(agreed, more)); !strings.Contains(diags.Error(), want) {
			t.Errorf("%s: got %v, want %q", more, diags, want)
		}
	}
	for _, more := range []string{"lifecycle {\n    ignore_changes = all\n  }", "lifecycle {\n    destroy = false\n  }"} {
		if _, diags := l.plan(disk("", more)); !strings.Contains(diags.Error(), "is not empty") {
			t.Errorf("%s: got %v, want an error", more, diags)
		}
		l.wantShown(l.want([]string{"disk.system: update"}, disk(agreed, more)), "ERASES")
	}
	if d.writes != 0 {
		t.Error("the disk was written")
	}
}

func TestDeferredDiskIsNotErased(t *testing.T) {
	l, d := newDiskLab(t, "1234")
	plan := l.want([]string{"disk.system: update"}, disk(fingerprintOf("1234"), ""))
	// As if its machine was only known during the apply.
	change := *plan.Changes[0]
	change.deferred, change.Actual = &deferred{target: change.target}, nil
	plan.engine, plan.current = &Engine{}, plan.configuration
	defer func() { plan.engine = nil }()
	if err := plan.settle(&change, false); err == nil || !strings.Contains(err.Error(), "it would erase "+diskName+" (1234), which the plan did not show") {
		t.Errorf("got %v, want an error", err)
	}
	if d.writes != 0 {
		t.Error("the disk was written")
	}
}
