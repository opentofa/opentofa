// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

// TestObjectsOfTheVersion6 declares objects as the value of an attribute, which
// the version 5 of the protocol does not have.
func TestObjectsOfTheVersion6(t *testing.T) {
	o := newObjects(t)
	o.check(os.Remove(filepath.Join(o.configuration, "terraform-provider-test")))
	providertest.Link6(t, o.configuration)
	blocks := func(rules string) []string {
		return []string{thing("a", "name = \"a\"\nrule = "+rules), thing("b", `name = "b"`), o.secret("test_thing.a.rule[0].label")}
	}
	plan := o.expect([]string{"test_thing.a: create", "file.s: create", "test_thing.b: create"}, blocks("[{ port = 80 }]")...)
	o.shows(plan, "content: (known after apply)")
	o.apply(plan)
	o.content("port 80")
	o.expect(nil, blocks("[{ port = 80 }]")...)

	o.apply(o.expect([]string{"test_thing.a: update", "file.s: update"}, blocks(`[{ port = 80, label = "web" }, { port = 443 }]`)...))
	o.content("web")
	o.expect(nil, blocks(`[{ port = 80, label = "web" }, { port = 443 }]`)...)
	o.apply(o.expect([]string{"test_thing.b: delete", "file.s: delete", "test_thing.a: delete"}))
}
