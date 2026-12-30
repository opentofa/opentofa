// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

// newTunnelled returns a lab whose provider asks an API before it reads or changes
// something, and the address of this API. Once its plans are closed, no ssh of
// those that the test opened is left.
func newTunnelled(t *testing.T, opened int) (*objects, *transporttest.SSH, string) {
	ssh := transporttest.Install(t)
	t.Cleanup(func() { ssh.WantNothingLeft(t, opened) })
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	return newObjects(t), ssh, server.Listener.Addr().String()
}

// through declares the provider, which reaches the target through a host.
func (o *objects) through(host, target string) string {
	return "host \"server\" { " + host + " }\n" +
		"tunnel \"api\" {\n  host = host.server\n  address = \"" + target + "\"\n}\n" +
		"provider \"test\" {\n  dir = \"" + o.dir + "\"\n  api = tunnel.api.address\n}\n"
}

func remote(address string) string { return "address = \"" + address + "\"" }

func TestTunnelOfTwoProviders(t *testing.T) {
	o, ssh, api := newTunnelled(t, 2)
	providertest.LinkAs(t, o.configuration, "other")
	blocks := []string{o.through(remote("web"), api), "providers {\n  other = { source = \"./terraform-provider-other\" }\n}",
		"provider \"other\" {\n  dir = \"" + o.dir + "\"\n  api = \"${tunnel.api.host}:${tunnel.api.port}\"\n}",
		thing("a", `name = "a"`), strings.Replace(thing("b", `name = "b"`), "test_", "other_", 1)}
	plan := o.expect([]string{"other_thing.b: create", "test_thing.a: create"}, blocks...)
	// Nothing had to be read yet.
	if started := ssh.Started(t); len(started) > 0 {
		t.Errorf("got %v, want no connection yet", started)
	}
	o.apply(plan)
	if started := ssh.Started(t); len(started) != 1 {
		t.Errorf("got %v, want one connection", started)
	}
	// Another command has another port, which is not a change.
	o.expect(nil, blocks...)

	saved, err := o.store.Read()
	o.check(err)
	text, err := json.Marshal(saved)
	o.check(err)
	if strings.Contains(string(text), "127.0.0.1") {
		t.Errorf("the state has the address of a tunnel: %s", text)
	}
}

// What the machine runs may be installed by the same apply.
func TestTunnelToWhatIsNotThereYet(t *testing.T) {
	o, _, _ := newTunnelled(t, 1)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	o.check(err)
	o.check(reserved.Close())
	target := reserved.Addr().String()
	plan := o.expect([]string{"test_thing.a: create"}, o.through(remote("web"), target), thing("a", `name = "a"`))
	listener, err := net.Listen("tcp", target)
	if err != nil {
		t.Skipf("another program took the port: %v", err)
	}
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	o.apply(plan)
}

// The address of the machine is only known during the apply, and so are the
// tunnel and the configuration of the provider.
func TestTunnelToAMachineThatIsNotThereYet(t *testing.T) {
	o, _, api := newTunnelled(t, 1)
	providertest.LinkAs(t, o.configuration, "other")
	blocks := []string{o.through("address = replace(other_thing.server.id, \"id of \", \"\")", api), "providers {\n  other = { source = \"./terraform-provider-other\" }\n}",
		"provider \"other\" { dir = \"" + o.dir + "\" }",
		strings.Replace(thing("server", `name = "web"`), "test_", "other_", 1), thing("a", `name = "a"`)}
	plan := o.expect([]string{"other_thing.server: create", "test_thing.a: create"}, blocks...)
	o.apply(plan)
}

func TestTunnelOfThisComputer(t *testing.T) {
	o, _, api := newTunnelled(t, 0)
	blocks := []string{o.through(`connection = "local"`, api), thing("a", `name = "a"`)}
	o.apply(o.expect([]string{"test_thing.a: create"}, blocks...))
	o.expect(nil, blocks...)
}

func TestTunnelFailures(t *testing.T) {
	const reason = "Failure of tunnel.api"
	const unreachable = "cannot reach unreachable: ssh: connect to host unreachable port 22: No route to host"
	broken := func(o *objects, api string) string { return o.through(remote(transporttest.Unreachable), api) }
	wantReason := func(t *testing.T, got string) {
		t.Helper()
		if !strings.Contains(got, reason) || !strings.Contains(got, unreachable) {
			t.Errorf("got %q, want why the tunnel failed", got)
		}
	}
	// Each step that uses the provider tells it.
	t.Run("read", func(t *testing.T) {
		o, _, api := newTunnelled(t, 2)
		o.apply(o.expect([]string{"test_thing.a: create"}, o.through(remote("web"), api), thing("a", `name = "a"`)))
		_, diags := o.planned(New, false, broken(o, api), thing("a", `name = "a"`))
		wantReason(t, withoutPosition(diags).Error())
	})
	t.Run("removal", func(t *testing.T) {
		o, _, api := newTunnelled(t, 2)
		o.apply(o.expect([]string{"test_thing.a: create"}, o.through(remote("web"), api), thing("a", `name = "a"`)))
		_, diags := o.planned(New, false, broken(o, api))
		wantReason(t, withoutPosition(diags).Error())
	})
	t.Run("data source", func(t *testing.T) {
		o, _, api := newTunnelled(t, 1)
		_, diags := o.planned(New, false, broken(o, api), data(`name = "a"`))
		wantReason(t, withoutPosition(diags).Error())
	})
	t.Run("apply", func(t *testing.T) {
		o, _, api := newTunnelled(t, 1)
		wantReason(t, o.try(o.expect([]string{"test_thing.a: create"}, broken(o, api), thing("a", `name = "a"`))).Error())
	})
	t.Run("delete", func(t *testing.T) {
		o, ssh, api := newTunnelled(t, 2)
		blocks := []string{o.through(remote("web"), api), thing("a", `name = "a"`)}
		o.apply(o.expect([]string{"test_thing.a: create"}, blocks...))
		plan := o.expect([]string{"test_thing.a: delete"}, blocks[0])
		kill(t, ssh)
		if err := o.try(plan); err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "the connection to web is lost") {
			t.Errorf("got %v", err)
		}
	})
	// The errors of a provider that uses no tunnel are its own.
	t.Run("another provider", func(t *testing.T) {
		o, _, api := newTunnelled(t, 1)
		providertest.LinkAs(t, o.configuration, "other")
		err := o.try(o.expect([]string{"other_thing.refused: create", "test_thing.a: create"}, broken(o, api),
			"providers {\n  other = { source = \"./terraform-provider-other\" }\n}", "provider \"other\" { dir = \""+o.dir+"\" }",
			thing("a", `name = "a"`), strings.Replace(thing("refused", `name = "refused"`), "test_", "other_", 1)))
		if err == nil || strings.Count(err.Error(), reason) != 1 {
			t.Errorf("got %v, want the failure of the tunnel once", err)
		}
	})
}

func kill(t *testing.T, ssh *transporttest.SSH) {
	t.Helper()
	for pid := range ssh.Started(t) {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Fatal(err)
		}
	}
}

// TestTunnelLostDuringTheApply stops ssh while an object is made: the next one
// fails, and the first is in the state.
func TestTunnelLostDuringTheApply(t *testing.T) {
	o, ssh, api := newTunnelled(t, 1)
	plan := o.expect([]string{"test_thing.a: create", "test_thing.b: create"}, o.through(remote("web"), api),
		thing("a", `name = "slow"`), thing("b", `name = test_thing.a.id`))
	done := make(chan error)
	go func() { done <- o.try(plan) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(o.dir, "started")); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("the change was not started")
		}
	}
	kill(t, ssh)
	o.check(os.WriteFile(filepath.Join(o.dir, "go"), nil, 0o600))
	if err := <-done; err == nil || !strings.Contains(err.Error(), "test_thing.b: ") || !strings.Contains(err.Error(), "the connection to web is lost") {
		t.Errorf("got %v", err)
	}
	saved, err := o.store.Read()
	o.check(err)
	if saved.Objects["test_thing.a"] == nil || saved.Objects["test_thing.b"] != nil {
		t.Errorf("got %v", saved.Objects)
	}
}

// What is only recalled, or whose data source is not needed any more, does not
// need the machine.
func TestDestroyWithoutTheTunnel(t *testing.T) {
	o, _, api := newTunnelled(t, 1)
	blocks := []string{o.through(remote(transporttest.Unreachable), api), data(`name = "a"`), o.file("a", "a", "text", "")}
	plan, diags := o.planned(Destroy, true, blocks...)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	o.same(plan, nil)
}
