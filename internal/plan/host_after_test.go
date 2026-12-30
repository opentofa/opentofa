// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport"
)

// powered is a machine that is off until an object of a provider turns it on.
type powered struct {
	*objects
	*fakeSystem
}

const (
	power     = "resource \"test_thing\" \"power\" {\n  name = \"power\"\n}\n"
	afterHost = "host \"vm\" {\n  address = \"vm\"\n  host_key = \"" + firstKey + "\"\n  depends_on = [test_thing.power]\n}\n"
)

func newPowered(t *testing.T) *powered {
	t.Helper()
	o, s := newObjects(t), newFakeSystem(t)
	p := &powered{o, s}
	// It takes a while to start.
	p.silent = 3
	o.dial = func(host transport.Host) (transport.Machine, error) {
		if _, err := os.Stat(providertest.Path(p.dir, "power")); err != nil {
			t.Error("the machine is reached before it is on")
		}
		return s.dial(host)
	}
	return p
}

// installed declares the machine with a system, and what goes on it.
func installed(more ...string) string {
	return power + strings.Replace(whole(more...), keyedHost, afterHost, 1)
}

func TestOneApplyStartsInstallsAndConfigures(t *testing.T) {
	p := newPowered(t)
	p.check(os.WriteFile(filepath.Join(p.root, "motd"), []byte("debian\n"), 0o644))
	plan := p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create", "file.a_motd: create"}, installed(aFile))
	p.shows(plan, "installed, then THE MACHINE RESTARTS", "once system.debian runs, whatever it brings there: that is overwritten", "Plan: 4 to create, and RESTARTS vm.")
	if len(p.reached) > 0 {
		t.Fatalf("the plan reached the machine, with %q", p.reached)
	}
	p.apply(plan)
	if got, err := os.ReadFile(filepath.Join(p.root, "motd")); err != nil || string(got) != "ours\n" {
		t.Errorf("got %q (%v), want the declared file on the installed system", got, err)
	}
	if p.reached[0] != firstKey || p.reached[len(p.reached)-1] != secondKey || p.writes != 1 || p.restarts != 1 {
		t.Errorf("got the keys %q, %d writes and %d restarts", p.reached, p.writes, p.restarts)
	}
	if !strings.Contains(p.said.String(), "waiting for vm to answer, 900 seconds at most") {
		t.Errorf("got %q, want what takes a while", p.said.String())
	}
	// Nothing makes it wait any more: only the installed key is accepted.
	p.reached = nil
	p.expect(nil, installed(aFile))
	if len(p.reached) != 1 || p.reached[0] != secondKey {
		t.Errorf("got the keys %q, want the one of the installed system only", p.reached)
	}
	p.apply(p.expect([]string{"file.note: create"}, installed(aFile, aNote)))
}

func TestStartedMachineThatIsNotTheOne(t *testing.T) {
	p := newPowered(t)
	p.shown = thirdKey
	plan := p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create", "file.a_motd: create"}, installed(aFile))
	p.wantRefused(plan, "another key", "changes not made because of a failure")
	if len(p.reached) != 4 || p.writes > 0 || p.known != nil {
		t.Errorf("got %d attempts and %d writes, want none after the wrong key", len(p.reached), p.writes)
	}
}

func TestStartedMachineThatDoesNotAnswer(t *testing.T) {
	p := newPowered(t)
	p.shown = ""
	configuration := strings.Replace(installed(aFile), "  depends_on = [test_thing", "  start_timeout = 1\n  depends_on = [test_thing", 1)
	plan := p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create", "file.a_motd: create"}, configuration)
	started := time.Now()
	err := p.try(plan)
	var unreachable *transport.Unreachable
	if !errors.As(err, &unreachable) || !strings.Contains(err.Error(), "does not answer after 1 seconds") || time.Since(started) < time.Second {
		t.Fatalf("got %v after %s", err, time.Since(started))
	}
	// What was made is kept, and the next apply goes on from there.
	p.shown = firstKey
	p.apply(p.expect([]string{"disk.system: create", "system.debian: create", "file.a_motd: create"}, configuration))
	p.expect(nil, configuration)
}

// TestInstallationThatThePlanDoesNotShow starts a machine that was installed, and whose disk is
// no longer the one of the state.
func TestInstallationThatThePlanDoesNotShow(t *testing.T) {
	p := newPowered(t)
	p.apply(p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create"}, installed()))
	again := strings.Replace(installed(), "name = \"power\"", "name = \"power\"\n  size = 2", 1)
	plan := p.expect([]string{"test_thing.power: update", "disk.system: update", "system.debian: update"}, again)
	if text := p.shows(plan); strings.Contains(text, "RESTARTS") {
		t.Errorf("the system already runs, and the plan tells:\n%s", text)
	}
	p.key = ""
	p.wantRefused(plan, "the plan did not show")
	if p.writes != 1 || p.restarts != 1 {
		t.Errorf("got %d writes and %d restarts, want nothing more", p.writes, p.restarts)
	}
}

func TestHostAfterAnotherMachine(t *testing.T) {
	l, s := newSystemLab(t)
	off := s.dial
	started := filepath.Join(l.files, "started")
	l.dial = func(host transport.Host) (transport.Machine, error) {
		if _, err := os.Stat(started); err != nil {
			t.Error("the machine is reached before it is on")
		}
		return off(host)
	}
	o := &objects{lab: l, dir: t.TempDir()}
	providertest.Link(t, l.configuration)
	start := l.file("start", "started", "on", "")
	host := strings.Replace(afterHost, "test_thing.power", "file.start", 1)
	configuration := start + host + aFile
	s.runs, s.root = true, t.TempDir()
	o.apply(o.expect([]string{"file.start: create", "file.a_motd: create"}, configuration))
	o.expect(nil, configuration)
}

func TestProviderThroughAMachineThatIsNotInstalled(t *testing.T) {
	p := newPowered(t)
	providertest.LinkAs(t, p.configuration, "other")
	// The providers of the lab are in its own block.
	through := "providers { other = { source = \"./terraform-provider-other\" } }\ntunnel \"api\" {\n  host = host.vm\n  address = \"127.0.0.1:80\"\n}\nprovider \"other\" { dir = tunnel.api.address }\n"
	_, diags := p.planned(New, false, installed(), through)
	if !diags.HasErrors() || !strings.Contains(diags.Error(), `the provider "other" needs host.vm, which is only reached during the apply, before system.debian is installed there`) {
		t.Errorf("got %v", diags)
	}
}

// TestStartedMachineInASavedPlan checks that a saved plan is refused once it would reach
// another machine, or accept another key, even if it reached none.
func TestStartedMachineInASavedPlan(t *testing.T) {
	p := newPowered(t)
	sums := func(before, after string) map[string]savedChange {
		plan, diags := p.planned(New, false, strings.Replace(installed(aFile), before, after, 1))
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		changes, _, err := plan.sums()
		p.check(err)
		return changes
	}
	first := sums("", "")
	if !maps.Equal(first, sums("", "")) {
		t.Error("the same plan has other sums")
	}
	if maps.Equal(first, sums(firstKey, thirdKey)) {
		t.Error("the plan does not depend on the key")
	}
	if maps.Equal(first, sums("address = \"vm\"", "address = \"other\"")) {
		t.Error("the plan does not depend on the address")
	}
}

// TestStartedMachineOneChangeAtATime makes two changes on a machine that the plan did not
// reach: a failure stops what follows there, as on the others.
func TestStartedMachineOneChangeAtATime(t *testing.T) {
	p := newPowered(t)
	p.runs, p.silent = true, 0
	p.before[agent.Write] = func() { p.boots++ }
	plan := p.expect([]string{"test_thing.power: create", "file.a_motd: create", "file.note: create"}, power, afterHost, aFile, aNote)
	p.wantRefused(plan, "file.a_motd: the connection is lost", "file.note: it is on the same machine as file.a_motd")
}

// TestInstalledMachineThatMoved starts a machine that was installed at another address: only
// the key of its system is accepted there, not the one that the host still declares.
func TestInstalledMachineThatMoved(t *testing.T) {
	p := newPowered(t)
	p.apply(p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create"}, installed()))
	moved := strings.NewReplacer("name = \"power\"", "name = \"power\"\n  size = 2", "address = \"vm\"", "address = \"new\"").Replace(installed(aFile))
	plan, diags := p.planned(New, false, moved)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	p.reached = nil
	err := p.try(plan)
	if len(p.reached) == 0 || slices.Contains(p.reached, firstKey) {
		t.Errorf("got the keys %q (%v), want the one of the installed system only", p.reached, err)
	}
}

// TestInstalledMachineThatIsOff starts again a machine that the state knows: what it has is not
// touched until it answers.
func TestInstalledMachineThatIsOff(t *testing.T) {
	p := newPowered(t)
	p.tolerant = true
	p.apply(p.expect([]string{"test_thing.power: create", "disk.system: create", "system.debian: create", "file.a_motd: create"}, installed(aFile)))
	p.check(os.Remove(providertest.Path(p.dir, "power")))
	dial := p.dial
	p.objects.dial = func(host transport.Host) (transport.Machine, error) {
		if _, err := os.Stat(providertest.Path(p.dir, "power")); err != nil {
			return nil, &transport.Unreachable{Err: errors.New("no route to host")}
		}
		return dial(host)
	}
	plan := p.expect([]string{"test_thing.power: create"}, installed(aFile))
	p.shows(plan, "host.vm: unreachable")
	p.apply(plan)
	p.expect(nil, installed(aFile))
	if p.writes != 1 || p.restarts != 1 {
		t.Errorf("got %d writes and %d restarts, want nothing more", p.writes, p.restarts)
	}
}
