// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// fleet is a lab of machines whose name is their address, and that can be off.
type fleet struct {
	*lab
	roots map[string]string
	// asked holds the addresses of the machines that were tried by the last plan.
	asked map[string]int
	// choice is the one of the next plans, and labels are those of the machines, in HCL.
	choice *Choice
	// replaced holds the addresses that they are asked to replace.
	replaced []string
	labels   map[string]string
	// limit is the number of changes at the same time, 0 for the usual one.
	limit int
}

func newFleet(t *testing.T, names ...string) *fleet {
	f := &fleet{lab: newLab(t), roots: map[string]string{}}
	for _, name := range names {
		f.roots[name] = t.TempDir()
	}
	f.on(names...)
	return f
}

// on tells which machines are not off.
func (f *fleet) on(names ...string) {
	f.remotes = map[string]string{}
	for _, name := range names {
		f.remotes[name] = f.roots[name]
	}
}

func (f *fleet) hosts() string {
	text := ""
	for _, name := range slices.Sorted(maps.Keys(f.roots)) {
		text += fmt.Sprintf("host %q {\n  address = %q\n  labels = {%s}\n}\n", name, name, f.labels[name])
	}
	return text
}

// at declares a file of a machine; more holds other arguments.
func at(host, name, content, more string) string {
	return fmt.Sprintf("resource \"file\" %q {\n  host = host.%s\n  path = \"/%s\"\n  content = %s\n  %s\n}\n", name, host, name, content, more)
}

// planned makes a plan with a planner, given the machines that are known to be away, nil to
// find them.
func (f *fleet) planned(planner func(*config.Config, *state.Store, Connect) (*Plan, hcl.Diagnostics), away []Away, blocks ...string) (*Plan, hcl.Diagnostics) {
	f.Helper()
	configuration := f.load(append(blocks, f.hosts())...)
	engine := NewEngine(f.Context(), nil)
	engine.SetAside(away)
	engine.Choose(f.choice, false)
	engine.Replace(f.replaced)
	engine.Limit(f.limit)
	configuration.Engine = engine
	f.asked = map[string]int{}
	connected := make(chan string, 1000)
	plan, diags := planner(configuration, f.store, func(host transport.Host) (transport.Machine, error) {
		connected <- host.Address
		return f.connect(host)
	})
	close(connected)
	for name := range connected {
		f.asked[name]++
	}
	if plan != nil {
		f.Cleanup(func() { f.check(plan.Close()) })
	} else {
		engine.Close()
	}
	return plan, diags
}

// expect plans the blocks, and checks the changes and what is set aside, as "address:
// action" and "address".
func (f *fleet) expect(want, aside []string, blocks ...string) *Plan {
	f.Helper()
	plan, diags := f.planned(New, nil, blocks...)
	f.same(plan, diags, want, aside)
	return plan
}

func (f *fleet) same(plan *Plan, diags hcl.Diagnostics, want, aside []string) {
	f.Helper()
	if diags.HasErrors() {
		f.Fatal(diags)
	}
	var got, left []string
	for _, change := range plan.Changes {
		if change.Action != None {
			got = append(got, change.Address+": "+string(change.Action))
		}
	}
	for _, one := range plan.Aside() {
		left = append(left, one.Address)
	}
	if !slices.Equal(got, want) || !slices.Equal(left, aside) {
		f.Fatalf("got %q and %q aside, want %q and %q", got, left, want, aside)
	}
}

func (f *fleet) saved() *state.State {
	f.Helper()
	saved, err := f.store.Read()
	f.check(err)
	return saved
}

// has checks which files the machines have, as "machine/name".
func (f *fleet) has(want ...string) {
	f.Helper()
	var got []string
	for name, root := range f.roots {
		entries, err := os.ReadDir(root)
		f.check(err)
		for _, entry := range entries {
			got = append(got, name+"/"+entry.Name())
		}
	}
	if slices.Sort(got); !slices.Equal(got, want) {
		f.Errorf("got the files %q, want %q", got, want)
	}
}

func TestUnreachableMachine(t *testing.T) {
	f := newFleet(t, "a", "b", "c")
	f.on("a", "c")
	blocks := []string{
		at("a", "one", `"1"`, ""),
		at("b", "two", `"2"`, ""),
		at("c", "three", "file.two.path", ""),
		at("c", "four", `"4"`, "depends_on = [file.three]"),
		at("c", "five", `"5"`, ""),
		`output "first" { value = file.one.path }` + "\n",
		`output "third" { value = file.three.content }` + "\n",
	}
	plan := f.expect([]string{"file.five: create", "file.one: create"}, []string{"file.four", "file.three", "file.two", "output.third"}, blocks...)
	if f.asked["b"] != 1 {
		t.Errorf("the machine that is off was tried %d times", f.asked["b"])
	}
	f.wantShown(plan, "host.b: unreachable\n  no route to host\n", "\n  file.two is set aside\n", "\n  file.three on c is set aside: it needs file.two\n",
		"\n  file.four on c is set aside: it needs file.three\n", "\n  output.third is set aside: it needs file.three\n",
		"Plan: 2 to create.\nNot complete: 4 set aside because of a machine that cannot be reached.\n")
	text, err := plan.Describe()
	f.check(err)
	var shown description
	f.check(json.Unmarshal(text, &shown))
	if len(shown.Unreachable) != 1 || shown.Unreachable[0].Address != "b" || shown.Unreachable[0].Hosts[0] != "host.b" || len(shown.SetAside) != 4 || shown.SetAside[1].Reason != "it needs file.two" || shown.SetAside[1].Unreachable != "b" {
		t.Errorf("got %s", text)
	}
	f.apply(plan)
	f.has("a/one", "c/five")
	saved := f.saved()
	if len(saved.Resources) != 2 || len(saved.Outputs) != 1 || saved.Outputs["first"] == nil {
		t.Errorf("got %v and the outputs %v", saved.Resources, saved.Outputs)
	}

	// Nothing is left on the others: it still does not look complete.
	plan = f.expect(nil, []string{"file.four", "file.three", "file.two", "output.third"}, blocks...)
	f.wantShown(plan, "Nothing to do on the machines that can be reached.\nNot complete: ")

	f.on("a", "b", "c")
	f.apply(f.expect([]string{"file.two: create", "file.three: create", "file.four: create"}, nil, blocks...))
	f.has("a/one", "b/two", "c/five", "c/four", "c/three")
	if saved := f.saved(); len(saved.Outputs) != 2 {
		t.Errorf("got the outputs %v", saved.Outputs)
	}

	// An output that is set aside keeps its value.
	f.on("a", "c")
	blocks[1] = at("b", "two", `"2"`, "mode = \"0600\"")
	blocks[2] = at("c", "three", `"${file.two.path} new"`, "")
	plan = f.expect(nil, []string{"file.four", "file.three", "file.two", "output.third"}, blocks...)
	f.apply(plan)
	if got := string(f.saved().Outputs["third"].Value); got != `"/two"` {
		t.Errorf("got %s, want the former value", got)
	}
}

// TestRemovalsWithAnUnreachableMachine no longer declares what a machine that is off has, and
// what this one needs.
func TestRemovalsWithAnUnreachableMachine(t *testing.T) {
	f := newFleet(t, "a", "b", "c")
	blocks := []string{at("a", "base", `"1"`, ""), at("a", "free", `"1"`, ""), at("b", "middle", "file.base.path", ""), at("c", "top", "file.middle.path", ""), "output \"o\" { value = file.middle.path }\n"}
	f.apply(f.expect([]string{"file.base: create", "file.free: create", "file.middle: create", "file.top: create"}, nil, blocks...))
	f.on("a", "c")
	before := f.saved()
	// What is removed goes after what needs it: the top one can go.
	want, aside := []string{"file.top: delete", "file.free: delete"}, []string{"file.base", "file.middle"}
	plan := f.expect(want, aside)
	f.wantShown(plan, "file.base on a is set aside: file.middle, which needs it, is set aside")
	destroyed, diags := f.planned(Destroy, nil, blocks...)
	f.same(destroyed, diags, want, aside)
	f.apply(destroyed)
	f.has("a/base", "b/middle")
	saved := f.saved()
	if saved.Outputs["o"] == nil {
		t.Error("the state lost the output of what stays")
	}
	if len(saved.Resources) != 2 || !same(saved.Resources["file.base"], before.Resources["file.base"]) || !same(saved.Resources["file.middle"], before.Resources["file.middle"]) {
		t.Errorf("got %v", saved.Resources)
	}
	f.on("a", "b", "c")
	destroyed, diags = f.planned(Destroy, nil, blocks...)
	f.same(destroyed, diags, []string{"file.middle: delete", "file.base: delete"}, nil)
	f.apply(destroyed)
	if f.has(); len(f.saved().Outputs) > 0 {
		t.Error("the outputs are still in the state")
	}
}

func TestMoveWithAnUnreachableMachine(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.apply(f.expect([]string{"file.x: create"}, nil, at("b", "x", `"1"`, "")))
	f.on("a")
	// Its former object cannot be deleted.
	plan := f.expect(nil, []string{"file.x"}, at("a", "x", `"1"`, ""))
	f.wantShown(plan, "file.x is set aside: it is still on host.b")
	f.on("a", "b")
	f.apply(f.expect([]string{"file.x: replace"}, nil, at("a", "x", `"1"`, "")))
	f.has("a/x")

	// It goes to a machine that is off, or gets a new name with what is set aside.
	f.on("a")
	f.expect(nil, []string{"file.x"}, at("b", "x", `"1"`, ""))
	renamed := strings.Replace(at("a", "x", "file.off.path", ""), `"file" "x"`, `"file" "y"`, 1)
	plan = f.expect(nil, []string{"file.off", "file.x", "file.y"}, at("b", "off", `"1"`, ""), renamed)
	f.wantShown(plan, "file.x on a is set aside: it becomes file.y")
	f.apply(plan)
	if f.has("a/x"); f.saved().Resources["file.x"] == nil {
		t.Error("the state lost what was to be renamed")
	}
}

// TestRenameOfWhatIsNeeded gives another name to what something needs on a machine that is
// off: its object does not change.
func TestRenameOfWhatIsNeeded(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.apply(f.expect([]string{"file.base: create", "file.user: create"}, nil, at("a", "base", `"1"`, ""), at("b", "user", "file.base.path", "")))
	f.on("a")
	renamed := strings.Replace(at("a", "base", `"1"`, ""), `"file" "base"`, `"file" "other"`, 1)
	f.apply(f.expect([]string{"file.other: rename"}, []string{"file.user"}, renamed, at("b", "user", "file.other.path", "")))
	f.on("a", "b")
	f.expect(nil, nil, renamed, at("b", "user", "file.other.path", ""))
}

func TestConditionsOfWhatIsAside(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.on("a")
	blocks := func(content string) []string {
		return []string{
			at("b", "off", `"1"`, "lifecycle {\n postcondition {\n condition = self.content == \"2\"\n error_message = \"never\"\n }\n }"),
			at("a", "on", `"`+content+`"`, "lifecycle {\n postcondition {\n condition = self.content == \"1\"\n error_message = \"not one\"\n }\n }"),
			at("a", "guarded", `"1"`, "lifecycle {\n precondition {\n condition = file.off.content == \"2\"\n error_message = \"never\"\n }\n }"),
		}
	}
	f.apply(f.expect([]string{"file.on: create"}, []string{"file.guarded", "file.off"}, blocks("1")...))
	_, diags := f.planned(New, nil, blocks("3")...)
	wantDetail(t, diags, "not one")
}

// TestFormerObjectOfWhatIsAside makes a new object first, while something that needs the
// former one is on a machine that is off.
func TestFormerObjectOfWhatIsAside(t *testing.T) {
	f := newFleet(t, "a", "b")
	base := func(path string) string {
		return strings.Replace(at("a", "base", `"1"`, "lifecycle { create_before_destroy = true }"), `"/base"`, `"/`+path+`"`, 1)
	}
	user := at("b", "user", "file.base.path", "")
	f.apply(f.expect([]string{"file.base: create", "file.user: create"}, nil, base("old"), user))
	f.on("a")
	plan := f.expect([]string{"file.base: replace"}, []string{"file.base (former object)", "file.user"}, base("new"), user)
	f.wantShown(plan, "file.base (former object) stays for a later plan, as file.user is set aside")
	f.apply(plan)
	f.has("a/new", "a/old", "b/user")
	// It waits as long as it is needed.
	f.expect(nil, []string{"file.base (former object)", "file.user"}, base("new"), user)
	// Or as long as nothing tells what the new one becomes.
	unknown := strings.Replace(base("new"), `"1"`, "file.off.path", 1)
	plan = f.expect(nil, []string{"file.base", "file.base (former object)", "file.off", "file.user"}, unknown, at("b", "off", `"1"`, ""), user)
	f.wantShown(plan, "file.base (former object) on a is set aside: it goes after file.base")
	// It is the same without anything that needs it any more.
	f.expect(nil, []string{"file.base", "file.base (former object)", "file.off", "file.user"}, unknown, at("b", "off", `"1"`, ""))
	f.on("a", "b")
	f.apply(f.expect([]string{"file.user: update", "file.base (former object): delete"}, nil, base("new"), user))
	f.has("a/new", "b/user")
}

// TestTriggersOfWhatIsAside changes what an action, or a replacement, on a machine that is
// off waits for: they are not forgotten.
func TestTriggersOfWhatIsAside(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.roots["b"] = "/"
	f.on("a", "b")
	log := f.path("log")
	replaced := strings.Replace(at("b", "replaced", `"1"`, "lifecycle { replace_triggered_by = [file.cause] }"), `"/replaced"`, `"`+f.path("replaced")+`"`, 1)
	action := func(name, more string) string {
		return "action \"command\" \"" + name + "\" {\n  host = host.b\n  command = \"echo " + name + " >>" + log + "\"\n  triggered_by = [file.cause]\n  " + more + "\n}\n"
	}
	blocks := func(content string) []string {
		return []string{at("a", "cause", `"`+content+`"`, ""), replaced, action("reload", ""), action("gone", "on_delete = true")}
	}
	f.apply(f.expect([]string{"file.cause: create", "file.replaced: create", "action.command.gone: run", "action.command.reload: run"}, nil, blocks("1")...))
	f.on("a")
	f.check(os.Remove(log))
	// They depend on what changes, and are on the machine that is off.
	f.apply(f.expect([]string{"file.cause: update"}, []string{"action.command.gone", "action.command.reload", "file.replaced"}, blocks("2")...))
	f.wantNoFile("log")
	// Another apply without it does not forget them either.
	f.apply(f.expect([]string{"file.more: create"}, []string{"action.command.gone", "action.command.reload", "file.replaced"}, append(blocks("2"), at("a", "more", `"1"`, ""))...))
	f.apply(f.expect([]string{"file.more: delete"}, []string{"action.command.gone", "action.command.reload", "file.replaced"}, blocks("2")...))
	f.on("a", "b")
	plan := f.expect([]string{"file.replaced: replace", "action.command.gone: run", "action.command.reload: run"}, nil, blocks("2")...)
	f.apply(plan)
	f.wantFile("log", "gone\nreload\n")
	f.expect(nil, nil, blocks("2")...)

	// What it is replaced for goes after it.
	f.on("a")
	f.check(os.Remove(log))
	f.expect(nil, []string{"action.command.gone", "file.cause", "file.replaced"})
	f.on("a", "b")
	f.apply(f.expect([]string{"file.cause: update", "file.replaced: delete", "action.command.gone: run", "action.command.reload: run"}, nil, blocks("3")[0], blocks("3")[2], blocks("3")[3]))
	f.check(os.Remove(log))
	// An action that comes after a removal is done later too.
	f.on("a")
	f.apply(f.expect([]string{"file.cause: delete"}, []string{"action.command.gone"}))
	f.wantNoFile("log")
	f.on("a", "b")
	f.apply(f.expect([]string{"action.command.gone: run"}, nil))
	f.wantFile("log", "gone\n")
}

func TestRefusalIsNotUnreachable(t *testing.T) {
	f := newFleet(t, "a", "b", "c")
	f.on("a")
	configuration := f.load(at("a", "one", `"1"`, ""), at("b", "two", `"2"`, ""), at("c", "three", `"3"`, ""), f.hosts())
	engine := NewEngine(t.Context(), nil)
	defer engine.Close()
	engine.SetAside(nil)
	configuration.Engine = engine
	_, diags := New(configuration, f.store, func(host transport.Host) (transport.Machine, error) {
		if host.Address == "b" {
			return nil, errors.New("Host key verification failed")
		}
		return f.connect(host)
	})
	wantDetail(t, diags, "Host key verification failed")
	f.has()
}

// losing is a machine that is lost before some requests.
type losing struct {
	transport.Machine
	when func(agent.Request) bool
	lost bool
}

func (l *losing) Do(request agent.Request) (*resource.Object, error) {
	if l.lost = l.lost || l.when(request); l.lost {
		return nil, &transport.Unreachable{Lost: true, Err: errors.New("the connection is lost")}
	}
	return l.Machine.Do(request)
}

// Close fails as ssh does once the machine is lost.
func (l *losing) Close() error {
	if l.lost {
		return errors.Join(l.Machine.Close(), errors.New("exit status 255"))
	}
	return l.Machine.Close()
}

func TestMachineLostDuringThePlan(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.wrap = func(machine transport.Machine) transport.Machine {
		return &losing{Machine: machine, when: func(request agent.Request) bool { return request.Key == "/lost" }}
	}
	plan := f.expect([]string{"file.kept: create"}, []string{"file.lost", "file.other"},
		at("a", "kept", `"1"`, ""), at("b", "lost", `"1"`, ""), at("b", "other", `"1"`, ""))
	f.wantShown(plan, "host.b: unreachable\n  the connection is lost\n")
}

func TestUnreachableDuringTheApply(t *testing.T) {
	for _, wave := range []int{0, 1} {
		f := newFleet(t, "a", "b", "c")
		f.wrap = func(machine transport.Machine) transport.Machine {
			return &losing{Machine: machine, when: func(request agent.Request) bool {
				return request.Operation == agent.Write && request.Object.Attributes["path"] == "/lost"
			}}
		}
		plan := f.expect([]string{"file.lost: create", "file.next: create", "file.needs: create", "file.zone: create"}, nil,
			at("a", "lost", `"1"`, ""), at("a", "next", `"1"`, "depends_on = [file.lost]"), at("b", "needs", "file.next.path", ""), at("c", "zone", `"1"`, "depends_on = []"),
			`output "o" { value = 1 }`+"\n")
		plan.WaveSize = wave
		err := f.try(plan)
		want := []string{"file.lost: the connection is lost", "that cannot be reached any more: ", "\n  file.next: it is on the same machine as file.lost", "\n  file.needs: it needs file.next"}
		kept := []string{"c/zone"}
		if wave > 0 {
			want, kept = append(want, "\n  file.zone: it comes after file."), nil
		}
		for _, one := range want {
			if err == nil || !strings.Contains(err.Error(), one) {
				t.Errorf("wave %d: got %v, want %q", wave, err, one)
			}
		}
		f.has(kept...)
		if saved := f.saved(); len(saved.Outputs) > 0 || len(saved.Resources) != len(kept) {
			t.Errorf("got %v and %v in the state", saved.Resources, saved.Outputs)
		}
	}
}

func TestRefreshWithAnUnreachableMachine(t *testing.T) {
	f := newFleet(t, "a", "b")
	blocks := []string{at("b", "base", `"1"`, ""), at("a", "user", "file.base.path", "")}
	f.apply(f.expect([]string{"file.base: create", "file.user: create"}, nil, blocks...))
	f.on("a")
	f.check(os.WriteFile(filepath.Join(f.roots["a"], "user"), []byte("other"), 0o644))
	// Only what is on the machine cannot be read.
	plan, diags := f.planned(Options{RefreshOnly: true}.Plan, nil, blocks...)
	f.same(plan, diags, []string{"file.user: refresh"}, []string{"file.base"})
	f.apply(plan)
	if f.saved().Resources["file.base"] == nil {
		t.Error("the state lost what is on the machine that is off")
	}
}

// TestSavedPlanWithAnUnreachableMachine applies a plan that was saved without a machine,
// which is back since.
func TestSavedPlanWithAnUnreachableMachine(t *testing.T) {
	f := newFleet(t, "a", "b")
	f.on("a")
	blocks := []string{at("a", "one", `"1"`, ""), at("b", "two", `"2"`, "")}
	aside := []string{"file.two"}
	plan := f.expect([]string{"file.one: create"}, aside, blocks...)
	saved, err := plan.Save(f.configuration, "", nil)
	f.check(err)
	if len(saved.Away) != 1 || saved.Away[0].Reason != "no route to host" {
		t.Fatalf("got %v", saved.Away)
	}

	f.on("a", "b")
	again, diags := f.planned(New, saved.Away, blocks...)
	f.same(again, diags, []string{"file.one: create"}, aside)
	f.check(saved.Check(again))
	if f.asked["b"] > 0 {
		t.Error("the machine that the plan leaves was reached")
	}
	// The same machine, with something else aside, is another plan.
	other, diags := f.planned(New, saved.Away, append(blocks, at("b", "three", `"3"`, ""))...)
	f.same(other, diags, []string{"file.one: create"}, []string{"file.three", "file.two"})
	if err := saved.Check(other); !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "file.three: set aside now") {
		t.Errorf("got %v", err)
	}
	complete, diags := f.planned(New, nil, blocks[0])
	f.same(complete, diags, []string{"file.one: create"}, nil)
	if err := saved.Check(complete); !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "file.two: set aside, and no longer") {
		t.Errorf("got %v", err)
	}
	f.apply(again)
	f.has("a/one")

	// Another machine that is off since stops all of it.
	f.on("b")
	_, diags = f.planned(New, saved.Away, blocks...)
	wantDetail(t, diags, "cannot reach a: no route to host")
}

func TestIsInstance(t *testing.T) {
	for _, tt := range []struct {
		pattern, address string
		want             bool
	}{
		{"file.a[?]", "file.a[0]", true},
		{"file.a[?]", `file.a["x"]`, true},
		{"file.a[?]", `file.a["x]\"[y"]`, true},
		{"file.a[?]", "file.a", false},
		{"file.a[?]", "file.ab[0]", false},
		{"file.a[?]", `file.a["x"].b`, false},
		{"file.a[?]", `file.a["x"`, false},
		{"module.m[?].file.a", `module.m["x"].file.a`, true},
		{"module.m[?].file.a[?]", `module.m["x"].file.a[12]`, true},
		{"module.m[?].file.a", `module.m["x"].file.b`, false},
		{"file.a", "file.a", true},
	} {
		if got := isInstance(tt.pattern, tt.address); got != tt.want {
			t.Errorf("%s of %s: got %t", tt.address, tt.pattern, got)
		}
	}
}

// aside checks what a plan sets aside, as "address: reason".
func (o *objects) aside(plan *Plan, want ...string) {
	o.Helper()
	var got []string
	for _, one := range plan.Aside() {
		got = append(got, one.Address+": "+one.Reason)
	}
	if !slices.Equal(got, want) {
		o.Errorf("got %q aside, want %q", got, want)
	}
}

// TestProviderOfAnUnreachableMachine has a provider that runs on a machine, or that goes
// through it, while the machine is off.
func TestProviderOfAnUnreachableMachine(t *testing.T) {
	const missing = `file.s: it needs data.test_thing.a`
	for name, tt := range map[string]struct {
		blocks func(o *objects, api, host string) string
		reason string
	}{
		"on it": {func(o *objects, _, host string) string {
			return "host \"server\" {\n" + remote(host) + "\n}\nprovider \"test\" {\n  run_on = host.server\n  dir = \"" + o.dir + "\"\n}\n"
		}, `its provider "test" runs on host.server`},
		"through it": {func(o *objects, api, host string) string { return o.through(remote(host), api) }, `its provider "test" goes through tunnel.api`},
	} {
		t.Run(name, func(t *testing.T) {
			o, _, api := newTunnelled(t, 7)
			o.agents = transporttest.Agents(t)
			o.check(os.Symlink("terraform-provider-test", filepath.Join(o.configuration, "terraform-provider-test_linux_"+runtime.GOARCH)))
			o.tolerant = true
			resources := []string{thing("a", `name = "a"`), thing("b", "count = 2\nname = \"b${count.index}\""), data(`name = "a"`),
				o.secret("data.test_thing.a.id"), "resource \"file\" \"free\" {\n  host = host.me\n  path = \"" + o.path("free") + "\"\n  content = \"1\"\n}",
				"resource \"file\" \"each\" {\n  for_each = toset([data.test_thing.a.id])\n  host = host.me\n  path = \"" + o.path("each") + "\"\n  content = each.value\n}",
				"output \"id\" {\n  value = data.test_thing.a.id\n}"}
			declared := func(host string) []string { return append([]string{tt.blocks(o, api, host)}, resources...) }
			o.made("a", "id of a")
			off := transporttest.Unreachable
			aside := []string{"data.test_thing.a: " + tt.reason, `file.each[?]: it needs data.test_thing.a`, missing, "output.id: it needs data.test_thing.a",
				"test_thing.a: " + tt.reason, "test_thing.b[0]: " + tt.reason, "test_thing.b[1]: " + tt.reason}
			plan := o.expect([]string{"file.free: create"}, declared(off)...)
			o.aside(plan, aside...)
			o.shows(plan, "host.server: unreachable\n")
			o.apply(plan)

			o.apply(o.expect([]string{"file.each[\"id of a\"]: create", "file.s: create", "test_thing.a: create", "test_thing.b[0]: create", "test_thing.b[1]: create"}, declared("web")...))
			before, err := o.store.Read()
			o.check(err)
			plan = o.expect(nil, declared(off)...)
			// The instances of the state are named, as they may be those of the block.
			o.aside(plan, aside[0], `file.each["id of a"]: its block has instances that are not known, file.each[?]`, aside[1], aside[2], aside[3], aside[4], aside[5], aside[6])
			o.apply(plan)

			// Nothing can be removed there, by any planner.
			for _, planner := range []func(*config.Config, *state.Store, Connect) (*Plan, hcl.Diagnostics){New, Destroy, Options{RefreshOnly: true}.Plan} {
				removed, diags := o.planned(planner, true, tt.blocks(o, api, off))
				if diags.HasErrors() {
					t.Fatal(diags)
				}
				o.aside(removed, aside[4], aside[5], aside[6])
			}
			after, err := o.store.Read()
			o.check(err)
			if !reflect.DeepEqual(before.Objects, after.Objects) || !reflect.DeepEqual(before.Outputs, after.Outputs) {
				t.Error("what is set aside changed in the state")
			}
			o.tolerant = false
			_, diags := o.planned(New, false, declared(off)...)
			if !diags.HasErrors() {
				t.Error("got a plan, want an error without what sets the machines aside")
			}
		})
	}
}

// TestSettingsOfAProviderFromWhatIsAside has a provider that gets a value of a machine that
// is off.
func TestSettingsOfAProviderFromWhatIsAside(t *testing.T) {
	o := newObjects(t)
	o.tolerant = true
	server := func(address string) string {
		return "host \"off\" { address = \"" + address + "\" }\nresource \"file\" \"dir\" {\n  host = host.off\n  path = \"/dir\"\n  content = \"" + o.dir + "\"\n}\nprovider \"test\" { dir = file.dir.content }\n"
	}
	blocks := func(address string) []string {
		return []string{server(address), thing("a", `name = "a"`), "output \"id\" { value = test_thing.a.id }"}
	}
	o.remote("on")
	o.apply(o.expect([]string{"file.dir: create", "test_thing.a: create"}, blocks("on")...))
	const reason = `test_thing.a: its provider "test" needs file.dir`
	plan := o.expect(nil, blocks("off")...)
	o.aside(plan, "file.dir: ", "output.id: it needs test_thing.a", reason)
	o.aside(o.expect(nil, server("off")), "file.dir: ", reason)
}

// TestLateConditionOfWhatIsAside has a condition that is only known during the apply, on
// what is set aside: it is not judged.
func TestLateConditionOfWhatIsAside(t *testing.T) {
	o := newObjects(t)
	o.tolerant = true
	plan := o.expect([]string{"test_thing.a: create"}, thing("a", `name = "a"`),
		"host \"off\" { address = \"off\" }\nresource \"file\" \"x\" {\n  host = host.off\n  path = \"/x\"\n  content = \"x\"\n  lifecycle {\n    postcondition {\n      condition = self.content == test_thing.a.id\n      error_message = \"never\"\n    }\n  }\n}")
	if text := o.shows(plan, "file.x is set aside"); strings.Contains(text, "Conditions") {
		t.Errorf("got a condition of what is set aside in:\n%s", text)
	}
	o.apply(plan)
}
