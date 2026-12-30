// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSysctl(t *testing.T) {
	live, saved := sysctlLive, sysctlSaved
	t.Cleanup(func() { sysctlLive, sysctlSaved = live, saved })
	sysctlLive, sysctlSaved = t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(sysctlLive, "net", "ipv4"), 0o700); err != nil {
		t.Fatal(err)
	}
	ports := filepath.Join(sysctlLive, "net", "ipv4", "ports")
	write(t, ports, "1\t2\n")
	want := Sysctl{}.Object(map[string]string{"name": "net.ipv4.ports", "value": "3   4"})
	if got, err := (Sysctl{}).Read("/", "net.ipv4.ports"); err != nil || got.Attributes["value"] != "1 2" || got.Satisfies(want) {
		t.Errorf("got %+v (%v), want the value of the kernel", got, err)
	}
	if err := (Sysctl{}).Write("/", want); err != nil {
		t.Fatal(err)
	}
	if got, err := (Sysctl{}).Read("/", "net.ipv4.ports"); err != nil || !got.Equal(want) {
		t.Errorf("got %+v (%v), want %+v", got, err, want)
	}
	if err := (Sysctl{}).Delete("/", "net.ipv4.ports"); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(sysctlSaved); err != nil || len(left) > 0 {
		t.Errorf("got %v (%v), want no file", left, err)
	}
	if content, err := os.ReadFile(ports); err != nil || string(content) != "3 4" {
		t.Errorf("got %q (%v), want the value to stay until the next start", content, err)
	}
	if got, err := (Sysctl{}).Read("/", "net.ipv4.none"); err != nil || got != nil {
		t.Errorf("got %+v (%v), want no parameter", got, err)
	}
	if _, err := (Sysctl{}).Read(t.TempDir(), "net.ipv4.ports"); err == nil {
		t.Error("a parameter was read on a system that does not run")
	}
	check := Sysctl{}.Arguments()["name"].Check
	for name, valid := range map[string]bool{"vm.swappiness": true, "net/ipv4/conf/eth0.1/rp_filter": true, "net/../../../etc/passwd": false, "swappiness": false, "a.b=c": false} {
		if got := check(name) == ""; got != valid {
			t.Errorf("%s: got valid %t, want %t", name, got, valid)
		}
	}
}
