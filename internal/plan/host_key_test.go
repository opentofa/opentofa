// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/transport"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

const (
	firstKey  = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	secondKey = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
)

// keyed is a lab that remembers with which keys each machine is reached.
type keyed struct {
	*lab
	mutex sync.Mutex
	keys  []string
}

func (k *keyed) connect(host transport.Host) (transport.Machine, error) {
	k.mutex.Lock()
	k.keys = append(k.keys, host.Address+": "+host.Keys)
	k.mutex.Unlock()
	return k.lab.connect(host)
}

func (k *keyed) plan(blocks ...string) (*Plan, hcl.Diagnostics) {
	k.Helper()
	k.keys = nil
	plan, diags := New(k.load(blocks...), k.store, k.connect)
	if plan != nil {
		k.Cleanup(func() { k.check(plan.Close()) })
	}
	return plan, diags
}

// apply plans what is wanted, applies it, and checks how the machine was reached.
func (k *keyed) apply(want []string, keys string, blocks ...string) *Plan {
	k.Helper()
	plan, diags := k.plan(blocks...)
	if diags.HasErrors() {
		k.Fatal(diags)
	}
	var got []string
	for _, change := range plan.Changes {
		if change.Action != None {
			got = append(got, change.Address+": "+string(change.Action))
		}
	}
	if !slices.Equal(got, want) {
		k.Errorf("got the plan %q, want %q", got, want)
	}
	if !slices.Equal(k.keys, []string{"a: " + keys}) {
		k.Errorf("got the connections %q, want one with %q", k.keys, keys)
	}
	k.lab.apply(plan)
	return plan
}

func (k *keyed) saved(want ...string) {
	k.Helper()
	saved, err := k.store.Read()
	k.check(err)
	for address, resource := range saved.Resources {
		if !slices.Equal(resource.HostKey, want) {
			k.Errorf("%s: got the keys %q in the state, want %q", address, resource.HostKey, want)
		}
	}
	for address, action := range saved.Actions {
		if !slices.Equal(action.HostKey, want) {
			k.Errorf("%s: got the keys %q in the state, want %q", address, action.HostKey, want)
		}
	}
}

func withKey(name, value string) string {
	return fmt.Sprintf("host %q {\n  address = \"a\"\n  host_key = %s\n}\n", name, value)
}

func TestHostKeyLife(t *testing.T) {
	k := &keyed{lab: newLab(t)}
	// An action only runs on a system that is not in a directory.
	k.remotes["a"] = "/"
	motd := strings.Replace(motd, "/motd", k.path("motd"), 1)
	action := "action \"command\" \"log\" {\n  host = host.web\n  command = \"true\"\n  on_delete = true\n  triggered_by = [file.motd]\n}\n"
	k.apply([]string{"file.motd: create", "action.command.log: run"}, firstKey, withKey("web", `"`+firstKey+`"`), motd, action)
	k.saved(firstKey)
	// The keys alone are no change, whatever their order, and the state follows them.
	both := firstKey + " " + secondKey
	k.apply(nil, both, withKey("web", `["`+secondKey+`", "`+firstKey+`", "`+secondKey+`"]`), motd, action)
	k.saved(firstKey, secondKey)
	k.apply(nil, "", host("web", "a"), motd, action)
	k.saved()
	k.apply(nil, secondKey, withKey("web", `"`+secondKey+`"`), motd, action)
	k.saved(secondKey)
	// Another name for the machine tells its keys.
	renamed := strings.ReplaceAll(motd, "host.web", "host.server")
	k.apply([]string{"action.command.log: forget"}, firstKey, withKey("server", `"`+firstKey+`"`), renamed)
	k.saved(firstKey)
	// Without its host, the state tells them.
	k.apply([]string{"file.motd: delete"}, firstKey)
	k.wantNoFile("motd")
}

func TestHostKeyNotKnownYet(t *testing.T) {
	k := &keyed{lab: newLab(t)}
	k.remote("a")
	_, diags := k.plan("variable \"key\" {}\n"+withKey("web", "[var.key, \""+firstKey+"\"]"), motd)
	wantDetail(t, diags, "Give one with -var")
	if len(k.keys) > 0 {
		t.Errorf("got the connections %q, want none before the keys are known", k.keys)
	}
}

func TestTwoHostKeysForAMachine(t *testing.T) {
	k := &keyed{lab: newLab(t)}
	k.remote("a")
	other := "resource \"file\" \"other\" {\n  host = host.db\n  path = \"/other\"\n  content = \"\"\n}\n"
	for _, second := range []string{host("db", "a"), withKey("db", `"`+secondKey+`"`)} {
		_, diags := k.plan(withKey("web", `"`+firstKey+`"`), second, motd, other)
		wantDetail(t, diags, "not the same host_key")
	}
	if _, diags := k.plan(withKey("web", `"`+firstKey+`"`), withKey("db", `["`+firstKey+`"]`), motd, other); diags.HasErrors() {
		t.Error(diags)
	}
}

// TestHostKeyInASavedPlan checks that a saved plan is refused once it would accept
// another key.
func TestHostKeyInASavedPlan(t *testing.T) {
	k := &keyed{lab: newLab(t)}
	k.remote("a")
	sums := func(key string) map[string]savedChange {
		plan, diags := k.plan(withKey("web", `"`+key+`"`), motd)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		changes, _, err := plan.sums()
		k.check(err)
		return changes
	}
	if first := sums(firstKey); !maps.Equal(first, sums(firstKey)) || maps.Equal(first, sums(secondKey)) {
		t.Error("the plan does not depend on the key, or not only on it")
	}
}

// TestHostKeysInAGroup plans two units of a stack for one machine: neither uses the
// connection that the other one checked.
func TestHostKeysInAGroup(t *testing.T) {
	group := newGroup(t, 0)
	errs := make([]error, 2)
	units, plans := make([]*keyed, 2), make([]*Plan, 2)
	for i, key := range []string{firstKey, secondKey} {
		k := &keyed{lab: newLab(t)}
		k.remote("a")
		configuration := k.load(withKey("web", `"`+key+`"`), motd)
		configuration.Engine = group.NewEngine(t.Context(), nil)
		plan, diags := New(configuration, k.store, k.connect)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		defer func() { k.check(plan.Close()) }()
		units[i], plans[i] = k, plan
	}
	each(2, func(i int) { errs[i] = units[i].try(plans[i]) })
	for i, key := range []string{firstKey, secondKey} {
		units[i].check(errs[i])
		if want := []string{"a: " + key}; !slices.Equal(units[i].keys, want) {
			t.Errorf("got the connections %q, want %q", units[i].keys, want)
		}
		units[i].saved(key)
	}
}

func TestDiscoverWithAHostKey(t *testing.T) {
	k := &keyed{lab: newLab(t)}
	_, _ = Discover(k.load(withKey("web", `"`+firstKey+`"`)), k.store, k.connect, Sought{Host: "web", Packages: []string{"tool"}})
	if want := []string{"a: " + firstKey}; !slices.Equal(k.keys, want) {
		t.Errorf("got the connections %q, want %q", k.keys, want)
	}
}

// wantKey checks that every ssh that was started expects a key.
func wantKey(t *testing.T, ssh *transporttest.SSH, key string) {
	t.Helper()
	started := ssh.Started(t)
	for _, arguments := range started {
		if !slices.ContainsFunc(arguments, func(one string) bool {
			return strings.HasPrefix(one, "KnownHostsCommand=") && strings.HasSuffix(one, " "+key)
		}) {
			t.Errorf("got %q, want the key %s", arguments, key)
		}
	}
	if len(started) == 0 {
		t.Error("no ssh was started")
	}
}

func TestTunnelWithAHostKey(t *testing.T) {
	o, ssh, api := newTunnelled(t, 2)
	blocks := func(key string) []string {
		return []string{o.through("\n"+remote("web")+"\nhost_key = \""+key+"\"\n", api), thing("a", `name = "a"`)}
	}
	o.apply(o.expect([]string{"test_thing.a: create"}, blocks(firstKey)...))
	wantKey(t, ssh, firstKey)
	o.expect(nil, blocks(secondKey)...)
}

func TestProviderOnAMachineWithAHostKey(t *testing.T) {
	o := newOnMachine(t, 1)
	plan := o.expect([]string{"test_thing.a: create"}, o.on(remote("web")+"\nhost_key = \""+firstKey+"\"", ""), thing("a", `name = "a"`))
	o.apply(plan)
	wantKey(t, o.ssh, firstKey)
	where := plan.Changes[0].object.machine
	if !strings.HasSuffix(where, " host_key="+firstKey) {
		t.Errorf("got the machine %q in the sum of the plan, want its key", where)
	}
}
