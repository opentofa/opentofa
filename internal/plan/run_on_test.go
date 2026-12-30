// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// onMachine is a lab whose provider can run on the machine web.
type onMachine struct {
	*objects
	ssh *transporttest.SSH
	// starts has a line for each start of the program that is for the machine.
	starts string
}

// newOnMachine returns a lab, which checks that no ssh of those that the test
// opened is left once its plans are closed.
func newOnMachine(t *testing.T, opened int) *onMachine {
	ssh := transporttest.Install(t)
	t.Cleanup(func() { ssh.WantNothingLeft(t, opened) })
	o := &onMachine{objects: newObjects(t), ssh: ssh, starts: filepath.Join(t.TempDir(), "starts")}
	o.agents = transporttest.Agents(t)
	o.remotes["web"] = "/"
	o.program("test", "linux_"+runtime.GOARCH)
	return o
}

// program puts the program of a provider for a platform next to the one of this
// computer. It tells when it starts.
func (o *onMachine) program(name, platform string) {
	o.Helper()
	text := fmt.Sprintf("#!/bin/sh\necho %s >>'%s'\nPROVIDERTEST_NAME=%s exec '%s'\n", name, o.starts, name, providertest.Program(o.T))
	o.check(os.WriteFile(filepath.Join(o.configuration, "terraform-provider-"+name+"_"+platform), []byte(text), 0o700))
}

func (o *onMachine) started(want ...string) {
	o.Helper()
	text, _ := os.ReadFile(o.starts)
	if got := strings.Fields(string(text)); !slices.Equal(got, want) {
		o.Errorf("got %q started on machines, want %q", got, want)
	}
}

// on declares the host of the provider, and the provider that runs there.
func (o *onMachine) on(host, more string) string {
	return "host \"server\" {\n" + host + "\n}\nprovider \"test\" {\n  run_on = host.server\n  dir = \"" + o.dir + "\"\n" + more + "\n}\n"
}

func (o *onMachine) fails(want []string, blocks ...string) string {
	o.Helper()
	_, diags := o.planned(New, false, blocks...)
	return o.has(withoutPosition(diags), want...)
}

func (o *onMachine) has(err error, want ...string) string {
	o.Helper()
	text := ""
	if err != nil {
		text = err.Error()
	}
	for _, one := range want {
		if !strings.Contains(text, one) {
			o.Errorf("got %q, want %q", text, one)
		}
	}
	return text
}

func TestLifeOnAMachine(t *testing.T) {
	o := newOnMachine(t, 5)
	server := o.on(remote("web"), "")
	plan := o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, server, thing("a", "name = \"a\"\nsize = 1"), thing("b", `name = test_thing.a.id`))
	o.shows(plan, "test_thing.a on server: create")
	text, err := plan.describe(time.Now())
	o.check(err)
	if !strings.Contains(string(text), `"address":"test_thing.a","host":"server"`) {
		t.Errorf("got %s", text)
	}
	o.apply(plan)
	// The same one is used for the plan and for all the changes.
	o.started("test")
	if said := o.said.String(); strings.Count(said, "\n") != 1 || !strings.HasPrefix(said, `Sending the provider "test" to host.server: linux_`+runtime.GOARCH+", ") {
		t.Errorf("got %q", said)
	}
	if _, err := os.Stat(providertest.Path(o.dir, "id of a")); err != nil {
		t.Error(err)
	}
	o.expect(nil, server, thing("a", "name = \"a\"\nsize = 1"), thing("b", `name = test_thing.a.id`))
	o.apply(o.expect([]string{"test_thing.a: update"}, server, thing("a", "name = \"a\"\nsize = 2"), thing("b", `name = test_thing.a.id`)))
	plan = o.expect([]string{"test_thing.b: delete"}, server, thing("a", "name = \"a\"\nsize = 2"), data(`name = "a"`), `output "size" { value = data.test_thing.a.size }`)
	o.apply(plan)
	if got := string(plan.Outputs()["size"].Value); got != "2" {
		t.Errorf("got %s", got)
	}
	destroyed, diags := o.planned(Destroy, true, server)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.same(destroyed, []string{"test_thing.a: delete"})
	o.shows(destroyed, "test_thing.a on server: delete")
	o.apply(destroyed)
	if left, err := filepath.Glob(filepath.Join(o.dir, "*")); err != nil || len(left) > 0 {
		t.Errorf("got %v and %v", left, err)
	}
	saved, err := o.store.Read()
	o.check(err)
	if len(saved.Objects) > 0 {
		t.Errorf("got %v", saved.Objects)
	}
}

// Without anything to read or change, the machine is not reached.
func TestMachineThatIsNotNeeded(t *testing.T) {
	o := newOnMachine(t, 0)
	o.expect(nil, o.on(remote(transporttest.Unreachable), ""))
	o.started()
}

func TestProvidersOnTwoMachines(t *testing.T) {
	o := newOnMachine(t, 2)
	providertest.LinkAs(t, o.configuration, "other")
	o.program("other", "linux_"+runtime.GOARCH)
	plan := o.expect([]string{"other_thing.b: create", "test_thing.a: create"},
		"host \"all\" {\n  for_each = { one = \"web1\", two = \"web2\" }\n  address = each.value\n}",
		"providers {\n  other = { source = \"./terraform-provider-other\" }\n}",
		"provider \"test\" {\n  run_on = host.all[\"one\"]\n  dir = \""+o.dir+"\"\n}",
		"provider \"other\" {\n  run_on = host.all[\"two\"]\n  dir = \""+o.dir+"\"\n}",
		thing("a", `name = "a"`), strings.Replace(thing("b", `name = "b"`), "test_", "other_", 1))
	o.shows(plan, `test_thing.a on all["one"]: create`, `other_thing.b on all["two"]: create`)
	o.apply(plan)
	o.started("other", "test")
	var hosts []string
	for _, arguments := range o.ssh.Started(t) {
		hosts = append(hosts, arguments[slices.Index(arguments, "--")+1])
	}
	if slices.Sort(hosts); !slices.Equal(hosts, []string{"web1", "web2"}) {
		t.Errorf("got %q", hosts)
	}
}

// The machine is made by the same apply: nothing reaches it before.
func TestProviderOnAMachineThatIsNotThereYet(t *testing.T) {
	o := newOnMachine(t, 1)
	providertest.LinkAs(t, o.configuration, "other")
	blocks := []string{o.on("address = replace(other_thing.server.id, \"id of \", \"\")", ""), "providers {\n  other = { source = \"./terraform-provider-other\" }\n}",
		"provider \"other\" { dir = \"" + o.dir + "\" }",
		strings.Replace(thing("server", `name = "web"`), "test_", "other_", 1), thing("a", `name = "a"`)}
	plan := o.expect([]string{"other_thing.server: create", "test_thing.a: create"}, blocks...)
	o.shows(plan, "test_thing.a on server: create", "planned once its provider is configured")
	o.started()
	o.apply(plan)
	o.started("test")

	// Once it manages objects, it must know where they are.
	unknown := strings.Replace(blocks[3], `"web"`, `"web2"`, 1)
	o.fails([]string{`The configuration of the provider "test" depends on what does not exist yet`}, blocks[0], blocks[1], blocks[2], unknown, blocks[4])
}

// TestObjectsAmongTheResourcesOfTheMachine makes an object after a file of the
// machine, and a file after the object, which has already written it.
func TestObjectsAmongTheResourcesOfTheMachine(t *testing.T) {
	o := newOnMachine(t, 1)
	file := func(name, path, more string) string {
		return fmt.Sprintf("resource \"file\" %q {\n  host = host.server\n  path = %q\n  content = \"\"\n  %s\n}", name, path, more)
	}
	plan := o.expect([]string{"file.go: create", "test_thing.a: create", "file.after: create"}, o.on(remote("web"), ""),
		file("go", filepath.Join(o.dir, "go"), ""), thing("a", "name = \"slow\"\ndepends_on = [file.go]"),
		file("after", providertest.Path(o.dir, "slow"), "depends_on = [test_thing.a]"))
	o.apply(plan)
	if text, err := os.ReadFile(providertest.Path(o.dir, "slow")); err != nil || len(text) > 0 {
		t.Errorf("got %q and %v, want the file that comes after", text, err)
	}
}

func TestProviderOfThisComputerInRunOn(t *testing.T) {
	o := newOnMachine(t, 0)
	local := o.on(`connection = "local"`, "")
	o.shows(o.expect([]string{"test_thing.a: create"}, local, thing("a", `name = "a"`)), "test_thing.a on server: create")
	o.started()
	if os.Geteuid() == 0 {
		return
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	o.check(os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\n[ \"$1 $2\" = \"-n --\" ] || exit 9\nshift 2\necho \"$@\" >>"+calls+"\nexec \"$@\"\n"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	o.apply(o.expect([]string{"test_thing.a: create"}, o.on(`connection = "local"`, "privileged = true"), thing("a", `name = "a"`)))
	o.started("test")
	if text, err := os.ReadFile(calls); err != nil || strings.Count(string(text), "--provider\n") != 1 {
		t.Errorf("got %q and %v, want one call of sudo", text, err)
	}
}

func TestProviderThatCannotStart(t *testing.T) {
	t.Run("unreachable", func(t *testing.T) {
		o := newOnMachine(t, 2)
		blocks := []string{o.on(remote(transporttest.Unreachable), ""), thing("a", `name = "a"`), data(`name = "a"`)}
		text := o.fails([]string{`the provider "test" does not run on host.server: cannot reach unreachable: ssh: connect to host unreachable port 22: No route to host`, "its first error tells why"}, blocks...)
		if strings.Count(text, "No route") != 1 {
			t.Errorf("got %q, want the reason once", text)
		}
		// A destroy does not need the data source.
		plan, diags := o.planned(Destroy, true, blocks[0], blocks[2])
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		o.same(plan, nil)
	})
	t.Run("removal", func(t *testing.T) {
		o := newOnMachine(t, 2)
		o.apply(o.expect([]string{"test_thing.a: create"}, o.on(remote("web"), ""), thing("a", `name = "a"`)))
		o.fails([]string{"test_thing.a: ", "cannot reach unreachable"}, o.on(remote(transporttest.Unreachable), ""))
	})
	t.Run("configuration", func(t *testing.T) {
		o := newOnMachine(t, 1)
		_, diags := o.planned(New, false, strings.Replace(o.on(remote("web"), ""), o.dir, "/none", 1), thing("a", `name = "a"`))
		if !diags.HasErrors() || diags[0].Summary != "No directory" || diags[0].Subject == nil || diags[0].Subject.Start.Line != 8 {
			t.Errorf("got %v", diags)
		}
	})
	t.Run("no program", func(t *testing.T) {
		o := newOnMachine(t, 1)
		o.other(t)
		o.fails([]string{"terraform-provider-test is for this computer, " + registry.ThisPlatform.String(), "terraform-provider-test_linux_"}, o.on(remote("web"), ""), thing("a", `name = "a"`))
	})
	t.Run("wrong program", func(t *testing.T) {
		o := newOnMachine(t, 1)
		platform := o.other(t)
		o.check(os.Symlink(providertest.Program(t), filepath.Join(o.configuration, "terraform-provider-test_"+platform)))
		o.fails([]string{"is not a program for " + platform + ": it is for the processor"}, o.on(remote("web"), ""), thing("a", `name = "a"`))
	})
	t.Run("another platform", func(t *testing.T) {
		o := newOnMachine(t, 1)
		o.program("test", o.other(t))
		o.apply(o.expect([]string{"test_thing.a: create"}, o.on(remote("web"), ""), thing("a", `name = "a"`)))
		o.started("test")
	})
}

// other has the machine tell another processor than the one of this computer, and
// returns its platform.
func (o *onMachine) other(t *testing.T) string {
	t.Helper()
	uname, name := "aarch64", "arm64"
	if runtime.GOARCH == "arm64" {
		uname, name = "x86_64", "amd64"
	}
	bin := t.TempDir()
	o.check(os.WriteFile(filepath.Join(bin, "uname"), []byte("#!/bin/sh\necho Linux "+uname+"\n"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	agents := transporttest.Agents(t)
	agents["agents/tofa-agent_linux_"+name+".gz"] = agents["agents/tofa-agent_linux_"+runtime.GOARCH+".gz"]
	o.agents = agents
	return "linux_" + name
}

// during applies a plan, and calls a function while the object named slow is made.
func (o *onMachine) during(plan *Plan, do func()) error {
	o.Helper()
	done := make(chan error)
	go func() { done <- o.try(plan) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(o.dir, "started")); err == nil {
			break
		} else if time.Now().After(deadline) {
			o.Fatal("the change was not started")
		}
	}
	do()
	return <-done
}

// TestMachineLostDuringTheApply stops ssh while an object is made.
func TestMachineLostDuringTheApply(t *testing.T) {
	o := newOnMachine(t, 3)
	o.tolerant = true
	server := o.on(remote("web"), "")
	o.apply(o.expect([]string{"test_thing.first: create"}, server, thing("first", `name = "first"`)))
	plan := o.expect([]string{"test_thing.a: create", "test_thing.b: create", "test_thing.first: update"}, server,
		thing("a", `name = "slow"`), thing("b", `name = test_thing.a.id`), thing("first", "name = \"first\"\nsize = 1\ndepends_on = [test_thing.b]"))
	err := o.during(plan, func() { kill(t, o.ssh) })
	o.has(err, "test_thing.a: ", `Failure of the provider "test" on host.server: the connection to web is lost`,
		"It may have been made without being in the state: look for it on host.server, then import it with tofa import", "changes not made because of a machine that cannot be reached any more: 2\n  test_thing.b: it needs test_thing.a\n  test_thing.first: it needs test_thing.b")
	saved, err := o.store.Read()
	o.check(err)
	if got := slices.Collect(maps.Keys(saved.Objects)); !slices.Equal(got, []string{"test_thing.first"}) {
		t.Errorf("got %q", got)
	}
	// The next command starts it again.
	o.check(os.WriteFile(filepath.Join(o.dir, "go"), nil, 0o600))
	o.apply(o.expect([]string{"test_thing.a: create"}, server, thing("a", `name = "slow"`), thing("first", `name = "first"`)))
}

func TestCrashOnAMachine(t *testing.T) {
	o := newOnMachine(t, 2)
	server := o.on(remote("web"), "")
	err := o.try(o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, server, thing("a", `name = "crash"`), thing("b", "name = \"b\"\ndepends_on = [test_thing.a]")))
	text := o.has(err, `Failure of the provider "test" on host.server: the provider stopped on web: panic: a test asked for it`, "It may have been made without being in the state")
	if strings.Count(text, "\n") > 40 {
		t.Errorf("got a long text: %s", text)
	}
	o.expect([]string{"test_thing.a: create"}, server, thing("a", `name = "a"`))
}

func TestImportOnAMachine(t *testing.T) {
	o := newOnMachine(t, 2)
	server := o.on(remote("web"), "")
	o.apply(o.expect([]string{"test_thing.a: create"}, server, thing("a", `name = "a"`)))
	o.check(os.RemoveAll(filepath.Join(o.configuration, ".tofa")))
	if imported := o.imported("test_thing.a", "a", server, thing("a", `name = "a"`)); imported.ID != "id of a" {
		t.Errorf("got %v", imported)
	}
	o.started("test", "test")
}

// TestSumOfTheMachine has a saved plan refused when its objects go to another place.
func TestSumOfTheMachine(t *testing.T) {
	o := newOnMachine(t, 3)
	sums := map[string]string{}
	for _, block := range []string{"", o.on(remote("web"), ""), o.on(remote("web2"), ""), o.on(remote("web")+"\nuser = \"me\"", "")} {
		plan := o.expect([]string{"test_thing.a: create"}, block, thing("a", `name = "a"`))
		sum, err := plan.Changes[0].sum()
		o.check(err)
		if other, ok := sums[sum]; ok {
			t.Errorf("%q and %q have the same sum", block, other)
		}
		sums[sum] = block
	}
}
