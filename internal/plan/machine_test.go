// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/transport"
)

// remote adds a machine at an address and returns the path of its motd.
func (l *lab) remote(address string) string {
	l.Helper()
	l.remotes[address] = l.TempDir()
	return filepath.Join(l.remotes[address], "motd")
}

func (l *lab) wantExists(path string, exists bool) {
	l.Helper()
	if _, err := os.Stat(path); exists != (err == nil) || err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.Errorf("%s: got %v, want it to exist: %t", path, err, exists)
	}
}

func wantDetail(t *testing.T, diags hcl.Diagnostics, want string) {
	t.Helper()
	if len(diags) != 1 || !strings.Contains(diags[0].Detail, want) {
		t.Errorf("got %v, want %q", diags, want)
	}
}

const motd = "resource \"file\" \"motd\" {\n  host = host.web\n  path = \"/motd\"\n  content = \"hello\\n\"\n}\n"

func host(name, address string) string {
	return "host \"" + name + "\" { address = \"" + address + "\" }\n"
}

func TestMachines(t *testing.T) {
	const dbMotd = "resource \"file\" \"motd\" {\n  host = host.db\n  path = \"/motd\"\n  content = \"hello\\n\"\n}\n"
	tests := []struct {
		name string
		// after replaces a file applied to web, at the address a.
		after      []string
		want       []string
		onA, onB   bool
		sameServer bool
	}{
		{"no change", []string{host("web", "a"), motd}, nil, true, false, false},
		{"resource moved to another host", []string{host("web", "a"), host("db", "b"), dbMotd}, []string{"file.motd: replace"}, false, true, false},
		{"old host no longer declared", []string{host("db", "b"), dbMotd}, []string{"file.motd: replace"}, false, true, false},
		{"host renamed", []string{host("db", "a"), dbMotd}, nil, true, false, false},
		{"address changed, same machine", []string{host("web", "b"), motd}, nil, true, true, true},
		{"resource removed", []string{host("web", "a")}, []string{"file.motd: delete"}, false, false, false},
		{"host and resource removed", nil, []string{"file.motd: delete"}, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t)
			onA, onB := l.remote("a"), l.remote("b")
			l.apply(l.want([]string{"file.motd: create"}, host("web", "a"), motd))
			l.wantExists(onA, true)
			if tt.sameServer {
				l.remotes["b"] = l.remotes["a"]
				delete(l.remotes, "a")
				onB = onA
			}
			l.apply(l.want(tt.want, tt.after...))
			l.wantExists(onA, tt.onA)
			l.wantExists(onB, tt.onB)
			l.want(nil, tt.after...)
		})
	}
}

func TestSameFileOnTwoHosts(t *testing.T) {
	l := newLab(t)
	onA, onB := l.remote("a"), l.remote("b")
	db := "resource \"file\" \"db\" {\n  host = host.db\n  path = \"/motd\"\n  content = \"db\\n\"\n}\n"
	l.apply(l.want([]string{"file.db: create", "file.motd: create"}, host("web", "a"), host("db", "b"), motd, db))
	l.wantExists(onA, true)
	l.wantExists(onB, true)

	_, diags := l.plan(host("web", "a"), host("db", "a"), motd, db)
	if !diags.HasErrors() || diags[0].Summary != "Managed twice" {
		t.Errorf("got %v, want one machine under two names to be found", diags)
	}
}

func TestUnreachableHostIsReportedOnce(t *testing.T) {
	l := newLab(t)
	other := "resource \"file\" \"other\" {\n  host = host.web\n  path = \"/other\"\n  content = \"\"\n}\n"
	if _, diags := l.plan(host("web", "a"), motd, other); len(diags) != 1 || diags[0].Summary != "Unreachable host" {
		t.Errorf("got %v, want one unreachable host", diags)
	}
}

func TestStateReachesTheMachine(t *testing.T) {
	l := newLab(t)
	l.remote("a")
	l.apply(l.want([]string{"file.motd: create"},
		"host \"web\" {\n  address = \"a\"\n  user = \"ops\"\n  port = 2222\n}\n",
		"resource \"file\" \"motd\" {\n  host = host.web\n  path = \"/motd\"\n  content = \"\"\n  privileged = true\n}\n"))
	saved, err := l.store.Read()
	l.check(err)
	got := saved.Resources["file.motd"]
	if got.Connection != config.ConnectionSSH || got.Address != "a" || got.User != "ops" || got.Port != 2222 || !got.Privileged {
		t.Errorf("got %+v", got)
	}
}

func TestPermissionDeniedSuggestsPrivileged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	l := newLab(t)
	path := l.remote("a")
	l.check(os.WriteFile(path, nil, 0o000))
	_, diags := l.plan(host("web", "a"), motd)
	wantDetail(t, diags, "privileged = true manages it as root")
}

func TestReachUnknownValue(t *testing.T) {
	l := newLab(t)
	_, diags := l.plan("variable \"address\" {}\nhost \"web\" { address = var.address }\n", motd)
	wantDetail(t, diags, "Give one with -var")
}

func TestCloseClosesEveryMachine(t *testing.T) {
	m := machines{connect: transport.Connector{}.Connect, open: map[string]transport.Machine{}}
	if _, err := m.get(transport.Host{Local: true}); err != nil {
		t.Fatal(err)
	}
	if err := m.close(); err != nil || len(m.open) != 0 {
		t.Errorf("got %d open machines (%v), want none", len(m.open), err)
	}
}
