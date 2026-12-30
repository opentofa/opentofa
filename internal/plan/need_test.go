// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// systemMachine has one disk, and a system that is installed on it once.
type systemMachine struct {
	transport.Machine
	system *fakeSystem
}

type fakeSystem struct {
	key string
	// known holds what the last request was given.
	known  map[string]string
	writes int
}

func (m systemMachine) Do(request agent.Request) (*resource.Object, error) {
	if request.Type != "system" {
		return m.Machine.Do(request)
	}
	s := m.system
	s.known = maps.Clone(request.Known)
	made := map[string]string{"system_id": "one", "host_key": s.key}
	switch {
	case request.Operation == agent.Write && request.Known["disk.table_uuid"] == "":
		return nil, errors.New("nothing prepared this disk")
	case request.Operation == agent.Write:
		s.writes++
		s.key = "SHA256:first"
		made["host_key"] = s.key
		return &resource.Object{Attributes: made}, nil
	case s.key == "":
		return nil, nil
	}
	maps.Copy(made, map[string]string{"distribution": "debian", "disk": diskName})
	return &resource.Object{Attributes: made}, nil
}

func newSystemLab(t *testing.T) (*lab, *fakeSystem) {
	t.Helper()
	l, _ := newDiskLab(t, "")
	s, before := &fakeSystem{}, l.wrap
	l.wrap = func(machine transport.Machine) transport.Machine { return systemMachine{before(machine), s} }
	return l, s
}

func system(disk string) string {
	return "resource \"system\" \"debian\" {\n  host = host.vm\n  disk = " + disk + "\n  hostname = \"web\"\n  authorized_keys = [\"ssh-ed25519 AAAA\"]\n}\n"
}

func TestSystemIsInstalledOnTheDiskOfTheState(t *testing.T) {
	l, s := newSystemLab(t)
	both := disk("", "") + system("disk.system.device")
	plan := l.want([]string{"disk.system: create", "system.debian: create"}, both)
	if s.known["disk.table_uuid"] != "" {
		t.Errorf("got %v, want no disk in the state yet", s.known)
	}
	l.apply(plan)
	// The disk was made by the same apply.
	if s.writes != 1 || s.known["disk.table_uuid"] != "table" || s.known["disk.root_uuid"] != "root" || s.known["system_id"] != "one" {
		t.Errorf("got %d writes and %v, want what the state has of the disk", s.writes, s.known)
	}
	l.want(nil, both)
	recorded, err := l.store.Read()
	l.check(err)
	if got := recorded.Resources["system.debian"].Attributes; got["host_key"] != "SHA256:first" || got["disk.table_uuid"] != "" {
		t.Errorf("got %v, want the key of the system in the state, and nothing of the disk", got)
	}
	s.key = "SHA256:other"
	plan = l.want([]string{"system.debian: refresh"}, both)
	l.wantShown(plan, "host_key: SHA256:first -> SHA256:other", "only the state changes")
	l.apply(plan)
	l.apply(l.want([]string{"system.debian: refresh"}, strings.Replace(both, `"web"`, `"db"`, 1)))
	l.apply(l.want([]string{"system.debian: forget"}, disk("", "")))
	if s.writes != 1 || s.key != "SHA256:other" {
		t.Errorf("got %d writes and the key %q, want the system as it was", s.writes, s.key)
	}
}

func TestSystemNeedsADiskOfItsHost(t *testing.T) {
	const elsewhere = "host \"other\" { address = \"other\" }\n"
	for name, configuration := range map[string]string{
		"no disk":              "host \"vm\" { address = \"vm\" }\n" + system(`"`+diskName+`"`),
		"no reference":         disk("", "") + system(`"`+diskName+`"`),
		"disk of another host": elsewhere + strings.Replace(disk("", ""), "host = host.vm", "host = host.other", 1) + system("disk.system.device"),
		"another disk":         disk("", "") + strings.Replace(system(`"/dev/disk/by-id/two"`), "hostname", "depends_on = [disk.system]\n  hostname", 1),
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := newSystemLab(t)
			l.remotes["other"] = t.TempDir()
			if _, diags := l.plan(configuration); !strings.Contains(diags.Error(), "Refer to it: disk = disk.NAME.device") {
				t.Errorf("got %v, want an error", diags)
			}
		})
	}
	l, _ := newSystemLab(t)
	l.want([]string{"disk.system: create", "system.debian: create"}, disk("", "")+strings.Replace(system(`"`+diskName+`"`), "hostname", "depends_on = [disk.system]\n  hostname", 1))
}

func TestDiskOfAnotherMachineIsNotTheNeededOne(t *testing.T) {
	recorded := func(address, table string) *state.Resource {
		return &state.Resource{Type: "disk", Connection: config.ConnectionSSH, Address: address, Attributes: map[string]string{"device": diskName, "table_uuid": table}}
	}
	p := &Plan{state: &state.State{Resources: map[string]*state.Resource{"disk.a": recorded("a", "one"), "disk.b": recorded("b", "two")}}}
	kind, _ := resource.Lookup("system")
	for address, want := range map[string]string{"a": "one", "b": "two", "c": ""} {
		needed := p.neededBy(&config.Config{}, transport.Host{Address: address}, kind, map[string]string{"disk": diskName})
		if got := needed["disk.table_uuid"]; got != want {
			t.Errorf("%s: got the disk %q, want %q", address, got, want)
		}
	}
	if needed := p.neededBy(&config.Config{}, transport.Host{Address: "a"}, kind, map[string]string{"disk": "/dev/disk/by-id/two"}); needed != nil {
		t.Errorf("got %v, want no other disk", needed)
	}
}
