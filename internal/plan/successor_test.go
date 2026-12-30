// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

const thirdKey = "SHA256:CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCA"

// fakeSystem is a machine that starts on a live system, whose key is the first one, and the
// system that is installed there, whose key is the second one.
type fakeSystem struct {
	*testing.T
	mutex sync.Mutex
	disk  *fakeDisk
	// key is the one of the installed system, empty until then.
	key string
	// known holds what the last request about the system was given.
	known  map[string]string
	writes int
	// root is the directory of the installed system. runs tells that it runs, and ran that it
	// already did when the state was last read.
	root string
	runs bool
	// shown is the key that the machine shows, empty when it does not answer.
	shown string
	// boots counts the starts: a connection does not outlive one.
	boots, restarts int
	// silent is the number of attempts without an answer after a restart.
	silent int
	// restarted replaces what a restart does.
	restarted func(*fakeSystem)
	// before is called before a request of an operation.
	before  map[agent.Operation]func()
	reached []string
	// operates has the actions succeed, and ran counts them.
	operates bool
	ran      int
}

type fakeBoot struct {
	transport.Machine
	system *fakeSystem
	boot   int
}

func (s *fakeSystem) dial(host transport.Host) (transport.Machine, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.reached = append(s.reached, host.Keys)
	if s.silent > 0 {
		s.silent--
		return nil, &transport.Unreachable{Err: errors.New("connection refused")}
	}
	if s.shown == "" {
		return nil, &transport.Unreachable{Err: errors.New("no route to host")}
	}
	if keys := strings.Fields(host.Keys); len(keys) > 0 && !slices.Contains(keys, s.shown) {
		return nil, &transport.Refused{Reason: "another key", Key: s.shown, Type: "ED25519"}
	} else if len(keys) == 0 && s.shown != firstKey {
		return nil, errors.New("the configuration of ssh does not know this key")
	}
	return diskMachine{&fakeBoot{&agent.Server{Root: s.root}, s, s.boots}, s.disk}, nil
}

func (b *fakeBoot) Do(request agent.Request) (*resource.Object, error) {
	s := b.system
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if do := s.before[request.Operation]; do != nil {
		do()
	}
	if b.boot != s.boots {
		return nil, &transport.Unreachable{Lost: true, Err: errors.New("the connection is lost")}
	}
	if request.Type != "system" {
		if !s.runs {
			s.Errorf("%s of a %s on the live system", request.Operation, request.Type)
			return nil, errors.New("the machine runs the live system")
		}
		if s.operates && request.Operation == agent.Run {
			s.ran++
			return nil, nil
		}
		return b.Machine.Do(request)
	}
	s.known = maps.Clone(request.Known)
	made := func() map[string]string {
		runs := "false"
		if s.runs {
			runs = "true"
		}
		return map[string]string{"system_id": "one", "host_key": s.key, "running": runs, "distribution": "debian", "disk": diskName}
	}
	switch {
	case request.Operation == agent.Write && request.Known["disk.table_uuid"] == "":
		return nil, errors.New("nothing prepared this disk")
	case request.Operation == agent.Write:
		s.writes++
		s.key = secondKey
		return &resource.Object{Attributes: made()}, nil
	case request.Operation == agent.Restart:
		if request.Known["system_id"] != "one" || request.Known["disk.table_uuid"] == "" {
			return nil, errors.New("this is not the system of the state")
		}
		s.restarts++
		s.boots++
		s.silent = 2
		if s.restarted != nil {
			s.restarted(s)
		} else {
			s.runs, s.shown = true, s.key
		}
		return nil, nil
	case s.key == "":
		return nil, nil
	case !s.runs && request.Known["running"] == "true":
		return nil, errors.New("the live system was started again")
	}
	return &resource.Object{Attributes: made()}, nil
}

func newSystemLab(t *testing.T) (*lab, *fakeSystem) {
	t.Helper()
	l, s := newLab(t), newFakeSystem(t)
	l.dial = s.dial
	return l, s
}

func newFakeSystem(t *testing.T) *fakeSystem {
	t.Helper()
	pause := restartPause
	restartPause = time.Millisecond
	t.Cleanup(func() { restartPause = pause })
	return &fakeSystem{T: t, disk: &fakeDisk{}, root: t.TempDir(), shown: firstKey, before: map[agent.Operation]func(){}}
}

const (
	keyedHost = "host \"vm\" {\n  address = \"vm\"\n  host_key = \"" + firstKey + "\"\n}\n"
	aFile     = "resource \"file\" \"a_motd\" {\n  host = host.vm\n  path = \"/motd\"\n  content = \"ours\\n\"\n}\n"
	aNote     = "resource \"file\" \"note\" {\n  host = host.vm\n  path = \"/note\"\n  content = \"new\\n\"\n}\n"
)

// whole declares a machine with a system and what goes on it.
func whole(more ...string) string {
	return keyedHost + strings.TrimPrefix(disk("", ""), "host \"vm\" { address = \"vm\" }\n") + system("disk.system.device") + strings.Join(more, "")
}

func (l *lab) recorded(address string) *state.Resource {
	l.Helper()
	recorded, err := l.store.Read()
	l.check(err)
	return recorded.Resources[address]
}

func (l *lab) wantRefused(plan *Plan, want ...string) {
	l.Helper()
	err := l.try(plan)
	for _, part := range want {
		if err == nil || !strings.Contains(err.Error(), part) {
			l.Fatalf("got %v, want %q", err, part)
		}
	}
}

func (l *lab) wantNoPlan(want string, resources ...string) {
	l.Helper()
	if _, diags := l.plan(resources...); !diags.HasErrors() || !strings.Contains(diags.Error(), want) {
		l.Fatalf("got %v, want %q", diags, want)
	}
}

func TestOneApplyInstallsAndConfigures(t *testing.T) {
	l, s := newSystemLab(t)
	// Debian brings a file.
	l.check(os.WriteFile(filepath.Join(s.root, "motd"), []byte("debian\n"), 0o644))
	configuration := whole(aFile, aNote)
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create", "file.note: create"}, configuration)
	l.wantShown(plan, "installed, then THE MACHINE RESTARTS", "once system.debian runs, whatever it brings there: that is overwritten", "+ours", "Plan: 4 to create, and RESTARTS vm.")
	text, err := plan.Describe()
	l.check(err)
	var shown struct {
		Changes []struct {
			Address      string
			AfterSystem  string `json:"after_system"`
			Restarts     bool
			MayOverwrite bool `json:"may_overwrite"`
		}
	}
	l.check(json.Unmarshal(text, &shown))
	for _, one := range shown.Changes {
		waits := strings.HasPrefix(one.Address, "file.")
		if one.Restarts != (one.Address == "system.debian") || waits != (one.AfterSystem == "system.debian") || waits != one.MayOverwrite {
			t.Errorf("got %+v in the JSON", one)
		}
	}
	l.apply(plan)
	if got, err := os.ReadFile(filepath.Join(s.root, "motd")); err != nil || string(got) != "ours\n" {
		t.Errorf("got %q (%v), want the declared file on the installed system", got, err)
	}
	if last := s.reached[len(s.reached)-1]; last != secondKey || s.writes != 1 || s.restarts != 1 {
		t.Errorf("got the keys %q, %d writes and %d restarts, want only the installed key", last, s.writes, s.restarts)
	}
	if got := l.recorded("system.debian"); got.Attributes["running"] != "true" || !slices.Equal(got.FormerKeys, []string{firstKey}) {
		t.Errorf("got %+v in the state", got)
	}
	// The host still declares the key of the live system.
	s.reached = nil
	l.want(nil, configuration)
	if !slices.Equal(s.reached, []string{secondKey}) {
		t.Errorf("got the keys %q, want the one of the installed system only", s.reached)
	}
	// Another resource goes on the installed system, and a removal too.
	l.apply(l.want([]string{"file.note: delete"}, whole(aFile)))
	plan = l.want([]string{"system.debian: forget"}, strings.Replace(whole(aFile), system("disk.system.device"), "", 1))
	l.wantShown(plan, "to be in host_key, to reach the host: "+secondKey)
}

func TestKeysOfAMachineThatWasInstalled(t *testing.T) {
	s := &succession{keys: []string{secondKey}, former: []string{firstKey}}
	for _, tt := range []struct {
		declared string
		runs     bool
		want     []string
	}{
		{firstKey, true, []string{secondKey}},
		{"", true, []string{secondKey}},
		{firstKey + " " + secondKey, true, []string{secondKey}},
		{firstKey + " " + thirdKey, true, []string{thirdKey}},
		{thirdKey, true, []string{thirdKey}},
		{firstKey, false, []string{firstKey + " " + secondKey}},
		{thirdKey, false, []string{secondKey + " " + thirdKey}},
		{"", false, []string{secondKey, ""}},
	} {
		s.runs = tt.runs
		var got []string
		for _, host := range s.hosts(transport.Host{Address: "a", Keys: tt.declared}) {
			got = append(got, host.Keys)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q, runs %v: got %q, want %q", tt.declared, tt.runs, got, tt.want)
		}
	}
}

func TestLiveSystemComesBackLater(t *testing.T) {
	l, s := newSystemLab(t)
	l.apply(l.want([]string{"disk.system: create", "system.debian: create"}, whole()))
	s.runs, s.shown = false, thirdKey
	s.boots++
	l.wantNoPlan("shows the key "+thirdKey, whole(aFile))
	l.wantNoPlan("nothing is installed again by itself", whole(aFile))
	// Its new key is declared: the machine is reached, and refused all the same.
	l.wantNoPlan("the live system was started again", strings.Replace(whole(aFile), firstKey, thirdKey, 1))
	if s.writes != 1 || s.restarts != 1 {
		t.Errorf("got %d writes and %d restarts, want nothing more", s.writes, s.restarts)
	}
}

func TestRestartThatFails(t *testing.T) {
	for name, tt := range map[string]struct {
		after func(*fakeSystem)
		want  []string
		// repaired is how somebody starts the installed system.
		lost bool
	}{
		"live system with a new key":    {func(s *fakeSystem) { s.shown = thirdKey }, []string{thirdKey, "in a loop", "Remove the medium", "the installation is kept"}, false},
		"live system with the same key": {func(*fakeSystem) {}, []string{"the same key as before", "started again on the system that installs it", "the installation is kept"}, false},
		"no restart":                    {func(s *fakeSystem) { s.silent = 0 }, []string{"still shows the same key", "did not restart", "the installation is kept"}, false},
		"no answer":                     {func(s *fakeSystem) { s.shown = "" }, []string{"does not answer", "Look at its console", "the installation is kept"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			l, s := newSystemLab(t)
			s.restarted = tt.after
			configuration := strings.Replace(whole(aFile), "hostname =", "restart_timeout = 1\n  hostname =", 1)
			plan := l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create"}, configuration)
			err := l.try(plan)
			for _, part := range tt.want {
				if err == nil || !strings.Contains(err.Error(), part) {
					t.Fatalf("got %v, want %q", err, part)
				}
			}
			var unreachable *transport.Unreachable
			if errors.As(err, &unreachable) != tt.lost {
				t.Errorf("got %v, want a lost machine: %v", err, tt.lost)
			}
			l.wantNoSuch(s, "motd")
			if got := l.recorded("system.debian").Attributes; got["running"] != "false" || got["host_key"] != secondKey {
				t.Errorf("got %v in the state, want the system that does not run", got)
			}
			// Somebody starts the right system.
			s.restarted, s.silent = nil, 0
			s.runs, s.shown = true, secondKey
			s.boots++
			l.apply(l.want([]string{"file.a_motd: create", "system.debian: refresh"}, configuration))
			l.want(nil, configuration)
			if s.writes != 1 {
				t.Errorf("got %d installations, want one", s.writes)
			}
		})
	}
}

func (l *lab) wantNoSuch(s *fakeSystem, name string) {
	l.Helper()
	if _, err := os.Stat(filepath.Join(s.root, name)); !errors.Is(err, os.ErrNotExist) {
		l.Errorf("%s: got %v, want no file", name, err)
	}
}

// TestCrashBeforeTheRestart stops tofa at the worst time: the system is installed, and the
// machine still runs the live one.
func TestCrashBeforeTheRestart(t *testing.T) {
	l, s := newSystemLab(t)
	l.check(os.WriteFile(filepath.Join(s.root, "motd"), []byte("debian\n"), 0o644))
	configuration := whole(aFile, aNote)
	s.before[agent.Restart] = func() {
		if got := l.recorded("system.debian"); got == nil || got.Attributes["host_key"] != secondKey {
			t.Error("the machine restarts before the state has its key")
		}
		s.boots++
		s.shown = ""
	}
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create", "file.note: create"}, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1))
	l.wantRefused(plan, "does not answer")
	clear(s.before)
	s.shown = firstKey
	plan = l.want([]string{"system.debian: update", "file.a_motd: create", "file.note: create"}, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1))
	l.wantShown(plan, "running: false -> true", "  THE MACHINE RESTARTS to run it", "once system.debian runs\n")
	// This apply did not install the system: what is there is not overwritten without being shown.
	l.wantRefused(plan, "file.a_motd: /motd already exists, which the plan could not tell")
	plan = l.want([]string{"file.a_motd: update", "file.note: create"}, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1))
	l.wantShown(plan, "already exists: it will be overwritten", "-debian")
	l.apply(plan)
	if s.writes != 1 || s.restarts != 1 {
		t.Errorf("got %d installations and %d restarts, want one of each", s.writes, s.restarts)
	}
}

// TestInstallationThatTheStateLost adopts a system whose result did not reach the state.
func TestInstallationThatTheStateLost(t *testing.T) {
	l, s := newSystemLab(t)
	l.apply(l.want([]string{"disk.system: create"}, strings.Replace(whole(), system("disk.system.device"), "", 1)))
	s.key = secondKey
	l.apply(l.want([]string{"system.debian: update", "file.note: create"}, whole(aNote)))
	l.want(nil, whole(aNote))
	if s.writes != 0 || s.restarts != 1 {
		t.Errorf("got %d installations and %d restarts, want only a restart", s.writes, s.restarts)
	}
}

func TestHostWithoutADeclaredKey(t *testing.T) {
	l, s := newSystemLab(t)
	configuration := strings.Replace(whole(aNote), "  host_key = \""+firstKey+"\"\n", "", 1)
	s.restarted = func(s *fakeSystem) { s.shown = "" }
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.note: create"}, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1))
	l.wantRefused(plan, "does not answer")
	s.restarted, s.shown, s.silent = nil, firstKey, 0
	l.apply(l.want([]string{"system.debian: update", "file.note: create"}, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1)))
	s.reached = nil
	l.want(nil, strings.Replace(configuration, "hostname =", "restart_timeout = 1\n  hostname =", 1))
	if !slices.Equal(s.reached, []string{secondKey}) {
		t.Errorf("got the keys %q, want the one of the installed system", s.reached)
	}
}

func TestInterruptedInstallation(t *testing.T) {
	for name, operation := range map[string]agent.Operation{"during the installation": agent.Write, "during the restart": agent.Restart} {
		t.Run(name, func(t *testing.T) {
			l, s := newSystemLab(t)
			group := newGroup(t, 0)
			configuration := l.load(whole(aNote))
			configuration.Engine = group.NewEngine(t.Context(), nil)
			plan, diags := New(configuration, l.store, l.connect)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			defer func() { l.check(plan.Close()) }()
			s.restarted = func(s *fakeSystem) { s.shown = "" }
			asked := 0
			s.before[operation] = func() {
				// The disk is written first.
				if asked++; operation == agent.Restart || asked == 1 {
					group.stopStarting()
				}
			}
			start := time.Now()
			l.wantRefused(plan, "interrupted", "next apply")
			if time.Since(start) > 10*time.Second {
				t.Error("the interruption waits for the machine")
			}
			clear(s.before)
			if want := operation == agent.Restart; (s.restarts == 1) != want {
				t.Errorf("got %d restarts, want one: %v", s.restarts, want)
			}
			s.restarted, s.shown, s.silent = nil, firstKey, 0
			l.apply(l.want([]string{"system.debian: update", "file.note: create"}, whole(aNote)))
			l.want(nil, whole(aNote))
			if s.writes != 1 {
				t.Errorf("got %d installations, want one", s.writes)
			}
		})
	}
}

func TestNothingComesBeforeASystem(t *testing.T) {
	l, _ := newSystemLab(t)
	first := strings.Replace(whole(aNote), "hostname =", "depends_on = [file.note]\n  hostname =", 1)
	l.wantNoPlan("Only a disk comes before", first)
	through := strings.Replace(whole(aNote), "device = \"", "depends_on = [file.note]\n  device = \"", 1)
	l.wantNoPlan("system.debian depends on file.note, on the same machine", through)
	action := "action \"command\" \"ready\" {\n  host = host.vm\n  command = \"true\"\n}\n"
	l.wantNoPlan("system.debian depends on action.command.ready", strings.Replace(whole(action), "hostname =", "depends_on = [action.command.ready]\n  hostname =", 1))
	l.wantNoPlan("already manages debian on the same machine", whole(), strings.Replace(system(`"/dev/disk/by-id/two"`), `"debian"`, `"other"`, 1))
	l.wantNoPlan("cannot be the one that is installed", strings.Replace(whole(), "address = \"vm\"\n  host_key = \""+firstKey+"\"", "connection = \"local\"", 1))
}

// TestFormerObjectsOfAReinstalledMachine plans what the state has of a machine whose disk was
// prepared again: nothing of it is looked for on the live system, nor removed from the new one.
func TestFormerObjectsOfAReinstalledMachine(t *testing.T) {
	l, s := newSystemLab(t)
	l.apply(l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: create", "file.note: create"}, whole(aFile, aNote)))
	recorded, err := l.store.Read()
	l.check(err)
	delete(recorded.Resources, "disk.system")
	delete(recorded.Resources, "system.debian")
	l.check(l.store.Write(recorded))
	s.disk.content, s.key, s.runs, s.shown, s.root = "", "", false, thirdKey, t.TempDir()
	s.boots++
	for _, name := range []string{"note", "motd"} {
		l.check(os.WriteFile(filepath.Join(s.root, name), []byte("debian\n"), 0o644))
	}
	moved := strings.Replace(aFile, "/motd", "/issue", 1)
	configuration := strings.Replace(whole(moved), firstKey, thirdKey, 1)
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.a_motd: replace", "file.note: forget"}, configuration)
	l.apply(plan)
	l.want(nil, configuration)
	for _, name := range []string{"note", "motd"} {
		if got, err := os.ReadFile(filepath.Join(s.root, name)); err != nil || string(got) != "debian\n" {
			t.Errorf("%s: got %q (%v), want the file of the new system as it is", name, got, err)
		}
	}
}

// TestInstallationIsOneMachineOfAWave installs two machines one after the other: a machine is
// in one wave from its disk to its health check, and stays unfinished when its restart fails.
func TestInstallationIsOneMachineOfAWave(t *testing.T) {
	l, all, text := newTwoSystems(t)
	for _, name := range []string{"db", "vm"} {
		text += "action \"health_check\" \"" + name + "\" {\n  host = host." + name + "\n  command = \"true\"\n}\n"
	}
	planned := func() *Plan {
		configuration := l.load(text)
		configuration.Engine = newGroup(t, 0).NewEngine(t.Context(), nil)
		plan, diags := New(configuration, l.store, l.connect)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		t.Cleanup(func() { l.check(plan.Close()) })
		l.check(plan.Roll(1, Limit{}))
		return plan
	}
	for _, s := range all {
		// An action only runs on a real system.
		s.operates = true
	}
	plan := planned()
	r := plan.rollOut(1)
	for i, change := range plan.Changes {
		if want := map[string]int{"db": 0, "vm": 1}[change.Host]; r.of[i] != want {
			t.Errorf("%s: got the wave %d, want %d", change.Address, r.of[i], want)
		}
	}
	all["db"].restarted = func(s *fakeSystem) { s.shown = thirdKey }
	l.wantRefused(plan, "wave 1 of 2: 1 of its 1 machines failed")
	saved, err := l.store.Read()
	l.check(err)
	if !maps.Equal(saved.UnfinishedHosts, map[string]bool{"db": true}) || all["vm"].writes != 0 {
		t.Errorf("got the hosts %v unfinished and %d other installations, want db only", saved.UnfinishedHosts, all["vm"].writes)
	}
	// Somebody starts the installed system: it comes first, and its health is checked.
	db := all["db"]
	db.restarted, db.silent, db.runs, db.shown = nil, 0, true, secondKey
	db.boots++
	plan = planned()
	l.wantShown(plan, "Waves: db | vm.", "did not finish them: db")
	l.apply(plan)
	if saved, err = l.store.Read(); err != nil || len(saved.UnfinishedHosts) > 0 {
		t.Errorf("got %v unfinished (%v), want none", saved.UnfinishedHosts, err)
	}
	if db.ran != 1 || all["vm"].ran != 1 || db.writes != 1 {
		t.Errorf("got %d and %d health checks, and %d installations of db, want one of each", db.ran, all["vm"].ran, db.writes)
	}
	l.want(nil, text)
}

// newTwoSystems returns two machines to install, vm and db, and the configuration of both.
func newTwoSystems(t *testing.T) (*lab, map[string]*fakeSystem, string) {
	t.Helper()
	l, all := newLab(t), map[string]*fakeSystem{"vm": newFakeSystem(t), "db": newFakeSystem(t)}
	l.dial = func(host transport.Host) (transport.Machine, error) { return all[host.Address].dial(host) }
	db := strings.NewReplacer(`"vm"`, `"db"`, "host.vm", "host.db", `"system" "debian"`, `"system" "db"`, `"disk" "system"`, `"disk" "db"`, "disk.system", "disk.db", `"note"`, `"db"`)
	return l, all, whole(aNote) + db.Replace(whole(aNote))
}

func TestOneOfTwoMachinesFails(t *testing.T) {
	for name, tt := range map[string]struct {
		wave, limit int
		// others tells whether the other machine is installed too.
		others bool
	}{"together": {0, 0, true}, "one at a time": {0, 1, true}, "in waves": {1, 0, false}} {
		t.Run(name, func(t *testing.T) {
			l, all, text := newTwoSystems(t)
			// The first one of the plan fails.
			all["db"].restarted = func(s *fakeSystem) { s.shown = thirdKey }
			group := newGroup(t, tt.limit)
			configuration := l.load(text)
			configuration.Engine = group.NewEngine(t.Context(), nil)
			plan, diags := New(configuration, l.store, l.connect)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			defer func() { l.check(plan.Close()) }()
			l.wantShown(plan, "and RESTARTS db, vm.")
			l.check(plan.Roll(tt.wave, Limit{}))
			l.wantRefused(plan, "system.db: ", "shows the key "+thirdKey)
			l.wantNoSuch(all["db"], "note")
			if _, err := os.Stat(filepath.Join(all["vm"].root, "note")); (err == nil) != tt.others {
				t.Errorf("got %v on the other machine, want it installed: %v", err, tt.others)
			}
			if got := all["vm"].writes; (got == 1) != tt.others {
				t.Errorf("got %d installations of the other machine, want one: %v", got, tt.others)
			}
		})
	}
}

func TestChoiceOfAMachineToInstall(t *testing.T) {
	l, all, text := newTwoSystems(t)
	configuration := l.load(text)
	engine := newGroup(t, 0).NewEngine(t.Context(), nil)
	engine.Choose(only("vm"), false)
	configuration.Engine = engine
	plan, diags := New(configuration, l.store, l.connect)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	defer func() { l.check(plan.Close()) }()
	l.wantShown(plan, "Plan: 3 to create, and RESTARTS vm.")
	l.apply(plan)
	if len(all["db"].reached) > 0 || all["vm"].restarts != 1 {
		t.Errorf("got %q and %d restarts, want only the chosen machine", all["db"].reached, all["vm"].restarts)
	}
}

// TestSystemInASavedPlan checks that a saved plan is refused once it would restart a machine
// that it did not tell about, or overwrite what it did not.
func TestSystemInASavedPlan(t *testing.T) {
	l, _ := newSystemLab(t)
	plan := l.want([]string{"disk.system: create", "system.debian: create", "file.note: create"}, whole(aNote))
	sums := func() map[string]savedChange {
		changes, _, err := plan.sums()
		l.check(err)
		return changes
	}
	first := sums()
	if !maps.Equal(first, sums()) {
		t.Error("the same plan has another sum")
	}
	system, note := plan.Changes[1], plan.Changes[2]
	system.restarts = false
	if sums()["system.debian"] == first["system.debian"] {
		t.Error("the sum does not tell that the machine restarts")
	}
	system.restarts = true
	waiting := note.after
	for name, other := range map[string]*awaited{"nothing awaited": nil, "another system": {"system.other", true}, "a system that is there": {waiting.address, false}} {
		if note.after = other; sums()["file.note"] == first["file.note"] {
			t.Errorf("%s: the sum is the same", name)
		}
	}
	note.after = waiting
	l.apply(plan)
}

func TestWhatIsKeptFromDestruction(t *testing.T) {
	l, s := newSystemLab(t)
	const protected = "  lifecycle {\n    prevent_destroy = true\n  }\n}\n"
	configuration := strings.ReplaceAll(whole(aNote), "\n}\n", "\n"+protected)
	configuration = strings.Replace(configuration, "\""+firstKey+"\"\n"+protected, "\""+firstKey+"\"\n}\n", 1)
	l.apply(l.want([]string{"disk.system: create", "system.debian: create", "file.note: create"}, configuration))
	l.want(nil, configuration)
	if s.writes != 1 {
		t.Errorf("got %d installations, want one", s.writes)
	}
}

// onServer declares a machine to install as the host of a tunnel or of a provider.
func onServer(more ...string) string {
	return strings.ReplaceAll(strings.TrimPrefix(whole(more...), keyedHost), "host.vm", "host.server")
}

func TestTunnelToAMachineThatIsInstalled(t *testing.T) {
	o, ssh, api := newTunnelled(t, 1)
	s := newFakeSystem(t)
	o.dial = s.dial
	blocks := []string{o.through("\naddress = \"vm\"\nhost_key = \""+firstKey+"\"\n", api), thing("a", `name = "a"`), onServer(aNote)}
	plan := o.expect([]string{"disk.system: create", "system.debian: create", "file.note: create", "test_thing.a: create"}, blocks...)
	o.wantShown(plan, "test_thing.a: create\n  once system.debian runs\n")
	if started := ssh.Started(t); len(started) > 0 {
		t.Errorf("got %v, want no connection yet", started)
	}
	o.apply(plan)
	wantKey(t, ssh, secondKey)
}

func TestProviderOnAMachineToInstall(t *testing.T) {
	o := newOnMachine(t, 1)
	s := newFakeSystem(t)
	o.dial = s.dial
	_, diags := o.planned(New, false, o.on("address = \"vm\"\nhost_key = \""+firstKey+"\"", ""), thing("a", `name = "a"`), onServer())
	wantDetail(t, diags, "Apply the installation without this provider first")
	if s.writes != 0 {
		t.Error("something was installed")
	}
}

// TestOtherStateOfAnInstalledMachine reaches the machine as another unit of a stack does, whose
// state has no system.
func TestOtherStateOfAnInstalledMachine(t *testing.T) {
	l, s := newSystemLab(t)
	l.apply(l.want([]string{"disk.system: create", "system.debian: create"}, whole()))
	other := newLab(t)
	other.dial = s.dial
	other.wantNoPlan("another key", keyedHost, aNote)
	other.apply(other.want([]string{"file.note: create"}, strings.Replace(keyedHost, firstKey, secondKey, 1), aNote))
}
