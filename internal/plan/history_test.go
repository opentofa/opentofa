// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"slices"
	"strings"
	"testing"
)

// told applies a plan and checks what the history tells of it, before and after.
func (l *lab) told(plan *Plan, before, after []string) {
	l.Helper()
	list := func(over bool) []string {
		var texts []string
		for _, one := range plan.Entries(over) {
			text := one.Address + " " + one.Action
			for name, told := range map[string]bool{" ERASES": one.Erases, " PURGED": one.Purged, " RESTARTS": one.Restarts} {
				if told {
					text += name
				}
			}
			if one.Former != "" {
				text += " from " + one.Former
			}
			if one.Result != "" {
				text += ": " + string(one.Result)
			}
			texts = append(texts, text)
		}
		return texts
	}
	if got := list(false); !slices.Equal(got, before) {
		l.Errorf("got %q before the apply, want %q", got, before)
	}
	_ = l.try(plan)
	if got := list(true); !slices.Equal(got, after) {
		l.Errorf("got %q after the apply, want %q", got, after)
	}
}

func TestHistoryTellsAnErasedDisk(t *testing.T) {
	l, d := newDiskLab(t, `10G, ext4 "photos"`)
	plan := l.want([]string{"disk.system: update"}, disk(fingerprintOf(d.content), ""))
	l.told(plan, []string{"disk.system update ERASES"}, []string{"disk.system update ERASES: done"})
	l, _ = newDiskLab(t, "")
	plan = l.want([]string{"disk.system: create"}, disk("", ""))
	l.told(plan, []string{"disk.system create"}, []string{"disk.system create: done"})
}

func TestHistoryTellsAnInstallation(t *testing.T) {
	l, _ := newSystemLab(t)
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create"}, whole(aFile))
	l.told(plan, []string{"disk.system create", "system.debian create RESTARTS", "file.a_motd create"},
		[]string{"disk.system create: done", "system.debian create RESTARTS: done", "file.a_motd create: done"})

	// The system is installed, and does not start.
	l, s := newSystemLab(t)
	s.restarted = func(s *fakeSystem) { s.shown = thirdKey }
	plan = l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create"}, whole(aFile))
	l.told(plan, []string{"disk.system create", "system.debian create RESTARTS", "file.a_motd create"},
		[]string{"disk.system create: done", "system.debian create RESTARTS: failed", "file.a_motd create: not made"})
}

func TestHistoryTellsAPurge(t *testing.T) {
	s := newServer(t)
	s.apply(s.want([]string{"package.web: create"}, purgedWeb))
	s.told(s.want([]string{"package.web: delete"}), []string{"package.web delete PURGED"}, []string{"package.web delete PURGED: done"})
}

func TestHistoryTellsTheOutputs(t *testing.T) {
	l := newLab(t)
	file := l.file("a", "a", "a\n", "")
	output := "output \"path\" { value = file.a.path }\n"
	l.told(l.want([]string{"file.a: create"}, file, output),
		[]string{"file.a create", "output.path create"}, []string{"file.a create: done", "output.path create: done"})
	other, diags := l.plan(file, strings.Replace(output, "file.a.path", `"other"`, 1))
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	l.told(other, []string{"output.path update"}, []string{"output.path update: done"})
	l.told(l.want([]string{"file.b: rename"}, strings.Replace(file, `"a"`, `"b"`, 1)),
		[]string{"file.b rename from file.a", "output.path delete"}, []string{"file.b rename from file.a: done", "output.path delete: done"})
	l.told(l.want(nil, strings.Replace(file, `"a"`, `"b"`, 1)), nil, nil)
}
