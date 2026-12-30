// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"slices"
	"testing"
	"time"
)

func TestHostAfterSomething(t *testing.T) {
	const others = `host "me" { connection = "local" }
resource "file" "a" {
  for_each = toset(["x", "y"])
  host     = host.me
}
`
	c, err := loadRemote(t, nil, others+`host "vm" {
  for_each   = toset(["x", "y"])
  address    = each.key
  depends_on = [file.a[each.key]]
}
host "quick" {
  address       = "quick"
  start_timeout = 30
}
host "asked" {
  address       = "asked"
  start_timeout = 0
  depends_on    = [file.a]
}
resource "file" "b" { host = host.vm["x"] }
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Resources["file.b"].Dependencies; !slices.Equal(got, []string{`file.a["x"]`}) {
		t.Errorf("got the dependencies %v, want what its host comes after", got)
	}
	for name, want := range map[string]time.Duration{`vm["x"]`: 15 * time.Minute, "quick": 30 * time.Second, "asked": 0, "me": 0} {
		if got := c.Hosts[name].StartTimeout(); got != want || c.Hosts[name].Waits {
			t.Errorf("host.%s: got %s and %v, want %s", name, got, c.Hosts[name].Waits, want)
		}
	}
}

func TestInvalidHostAfterSomething(t *testing.T) {
	for host, want := range map[string]string{
		`depends_on = [file.a]`:         "Dependency cycle",
		`depends_on = [file.none]`:      "file.none is not declared",
		`depends_on = [var.a]`:          "This is a list of references",
		`depends_on = "file.a"`:         "A static list expression is required",
		`start_timeout = 1.5`:           "whole number of seconds, from 0 to 7200",
		`start_timeout = 7201`:          "whole number of seconds, from 0 to 7200",
		`start_timeout = -1`:            "whole number of seconds, from 0 to 7200",
		`start_timeout = "a long time"`: "a number is required",
	} {
		_, err := loadRemote(t, nil, "host \"vm\" {\n  address = \"vm\"\n  "+host+"\n}\nresource \"file\" \"a\" { host = host.vm }\n")
		wantText(t, err, want)
	}
}
