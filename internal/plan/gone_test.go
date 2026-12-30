// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// inventory declares a host for each name, with a file on each one. The key of a host is
// its name, or what comes before = in it.
func inventory(lifecycle string, names ...string) []string {
	var machines []string
	for _, name := range names {
		key, address, found := strings.Cut(name, "=")
		if !found {
			address = key
		}
		machines = append(machines, fmt.Sprintf("%q = %q", key, address))
	}
	return []string{
		"locals { machines = {" + strings.Join(machines, ", ") + "} }\n",
		"host \"m\" {\n  for_each = local.machines\n  address = each.value\n  " + lifecycle + "\n}\n",
		"resource \"file\" \"motd\" {\n  for_each = host.m\n  host = host.m[each.key]\n  path = \"/motd\"\n  content = \"hello\"\n}\n",
	}
}

// newInventory returns the machines, without any other host than those of the blocks.
func newInventory(t *testing.T, names ...string) *fleet {
	f := newFleet(t, names...)
	f.on(names...)
	f.roots = map[string]string{}
	return f
}

func (f *fleet) made(names ...string) {
	f.Helper()
	plan, diags := f.planned(New, nil, inventory("", names...)...)
	if diags.HasErrors() {
		f.Fatal(diags)
	}
	f.apply(plan)
}

func (f *fleet) gone(plan *Plan) []goneHosts {
	f.Helper()
	text, err := plan.Describe()
	f.check(err)
	var shown description
	f.check(json.Unmarshal(text, &shown))
	return shown.Gone
}

func TestHostsThatLeave(t *testing.T) {
	f := newInventory(t, "a", "b", "c")
	f.made("a", "b", "c")
	f.wantNothingGone(f.expect(nil, nil, inventory("", "a", "b", "c")...))

	plan := f.expect([]string{`file.motd["b"]: delete`}, nil, inventory("", "a", "c")...)
	f.wantShown(plan, "No longer declared, with their resources:\n  1 of the 3 hosts of host.m: m[\"b\"]\n\nPlan: 1 to delete.\n")
	if got, want := f.gone(plan), []goneHosts{{Block: "host.m", Hosts: []string{`m["b"]`}, Known: 3}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// An inventory that answers nothing.
	f.wantShown(f.expect([]string{`file.motd["c"]: delete`, `file.motd["b"]: delete`, `file.motd["a"]: delete`}, nil, inventory("")...),
		`  ALL 3 hosts of host.m: m["a"], m["b"], m["c"]`)
	// The same machine has another key.
	f.wantNothingGone(f.expect([]string{`file.motd["new"]: rename`}, nil, inventory("", "new=a", "b", "c")...))
	// All that is destroyed leaves, whatever is declared.
	plan, diags := f.planned(Destroy, nil, inventory("", "a")...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	f.wantNothingGone(plan)
	// One that is off keeps what it has.
	delete(f.remotes, "b")
	f.wantNothingGone(f.expect(nil, []string{`file.motd["b"]`}, inventory("", "a", "c")...))
}

func (f *fleet) wantNothingGone(plan *Plan) {
	f.Helper()
	var text strings.Builder
	f.check(plan.Show(&text))
	if strings.Contains(text.String(), "No longer declared") || f.gone(plan) != nil {
		f.Errorf("a host leaves:\n%s", text.String())
	}
}

func TestManyHostsThatLeave(t *testing.T) {
	gone := goneHosts{Block: "host.m", Known: 20}
	for i := range 12 {
		gone.Hosts = append(gone.Hosts, fmt.Sprintf("m[%d]", i))
	}
	if got := gone.text(); !strings.HasPrefix(got, "12 of the 20 hosts of host.m: m[0], ") || !strings.HasSuffix(got, "m[9] and 2 more") {
		t.Errorf("got %q", got)
	}
}

// The resource of a host that is only renamed is no reason to tell that it leaves, and the
// one of a host that is declared may be removed.
func TestRemovalFromHostsThatStay(t *testing.T) {
	f := newInventory(t, "a")
	f.made("a")
	blocks := inventory("", "new=a")
	f.wantNothingGone(f.expect([]string{`file.motd["a"]: delete`}, nil, blocks[0], blocks[1]))
	if saved := f.saved(); len(saved.Resources) != 1 || saved.Resources[`file.motd["a"]`].Host != `m["a"]` {
		t.Errorf("got %v", saved.Resources)
	}
}

func TestOnlyTheBlocksThatLoseAHost(t *testing.T) {
	f := newFleet(t, "a", "b", "db")
	f.roots = map[string]string{"db": f.roots["db"]}
	file := at("db", "x", `"1"`, "")
	f.apply(f.expect([]string{`file.motd["a"]: create`, `file.motd["b"]: create`, "file.x: create"}, nil, append(inventory("", "a", "b"), file)...))
	plan := f.expect([]string{`file.motd["b"]: delete`}, nil, append(inventory("", "a"), file)...)
	if got, want := f.gone(plan), []goneHosts{{Block: "host.m", Hosts: []string{`m["b"]`}, Known: 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestTooManyHostsLeave(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	for _, tt := range []struct {
		limit   string
		left    int
		refused bool
	}{
		{"0", 4, true},
		{"1", 4, false},
		{"1", 3, true},
		{`"20%"`, 4, false},
		{`"20%"`, 3, true},
		{`"19%"`, 4, true},
		{"4", 0, true},
		{`"99%"`, 0, true},
		{`"100%"`, 0, false},
	} {
		t.Run(fmt.Sprintf("%s for %d", tt.limit, tt.left), func(t *testing.T) {
			f := newInventory(t, names...)
			f.made(names...)
			blocks := inventory("lifecycle { max_removed = "+tt.limit+" }", names[:tt.left]...)
			if tt.refused {
				f.refuses("max_removed allows "+strings.Trim(tt.limit, `"`)+": ", blocks...)
			} else if _, diags := f.planned(New, nil, blocks...); diags.HasErrors() {
				t.Error(diags)
			}
			if saved := f.saved(); len(saved.Resources) != len(names) {
				t.Errorf("got %d resources", len(saved.Resources))
			}
		})
	}
}

func TestMaxRemovedOfOtherPlans(t *testing.T) {
	f := newInventory(t, "a", "b")
	f.made("a", "b")
	const none = "lifecycle { max_removed = 0 }"
	// The same machines under other names stay.
	f.expect([]string{`file.motd["x"]: rename`, `file.motd["y"]: rename`}, nil, inventory(none, "x=a", "y=b")...)
	// What must be known is asked for once a host leaves.
	later := append(inventory("lifecycle { max_removed = var.later }", "a"), "variable \"later\" { type = number }\n")
	f.refuses("max_removed is not known yet", later...)
	// To destroy is to take all of them away.
	if _, diags := f.planned(Destroy, nil, inventory(none)...); diags.HasErrors() {
		t.Error(diags)
	}
	// What a choice leaves out does not leave.
	f.choice = only("m")
	f.refuses("max_removed allows 0", inventory(none, "a")...)
	f.choice = only(`m["a"]`)
	f.expect(nil, nil, inventory(none, "a")...)
}

// The machines come from what a provider reads: the size of its object is their number.
func TestHostsOfADataSource(t *testing.T) {
	o := newObjects(t)
	for i := range 4 {
		o.remotes[fmt.Sprintf("m%d", i)] = t.TempDir()
	}
	answer := func(size int) {
		o.check(os.WriteFile(providertest.Path(o.dir, "fleet"), fmt.Appendf(nil, `{"name":"fleet","size":%d,"id":"id","secret":"","rule":[]}`, size), 0o600))
	}
	blocks := []string{data(`name = "fleet"`),
		"host \"m\" {\n  for_each = toset([for i in range(data.test_thing.a.size) : \"m${i}\"])\n  address = each.key\n  lifecycle { max_removed = \"25%\" }\n}",
		"resource \"file\" \"motd\" {\n  for_each = host.m\n  host = host.m[each.key]\n  path = \"/motd\"\n  content = \"hello\"\n}"}
	answer(4)
	o.apply(o.expect([]string{`file.motd["m0"]: create`, `file.motd["m1"]: create`, `file.motd["m2"]: create`, `file.motd["m3"]: create`}, blocks...))
	answer(3)
	o.expect([]string{`file.motd["m3"]: delete`}, blocks...)
	refused := func(want string) {
		t.Helper()
		if _, diags := o.planned(New, false, blocks...); !diags.HasErrors() || !strings.Contains(diags.Error(), want) {
			t.Errorf("got %v, want %q", diags, want)
		}
	}
	for size, want := range []string{"ALL 4 hosts of host.m", "3 of the 4 hosts of host.m", "2 of the 4 hosts of host.m"} {
		answer(size)
		refused(want)
	}
	o.check(os.Remove(providertest.Path(o.dir, "fleet")))
	refused("No object has this name.")
}
