// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
)

func TestResourceOfAProvider(t *testing.T) {
	dir := configure(t, `providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "/objects" }
resource "test_thing" "a" { name = "a" }
`)
	providertest.Link(t, dir)
	for command, want := range map[string]string{"validate": "The configuration is valid.", "plan": "test_thing.a can be checked, but not planned"} {
		var stdout, stderr bytes.Buffer
		code := runFrom(t, []string{"-chdir=" + dir, command}, strings.NewReader(""), &stdout, &stderr)
		text := strings.Join(strings.Fields(stdout.String()+stderr.String()), " ")
		if (code == ExitOK) != (command == "validate") || !strings.Contains(text, want) {
			t.Errorf("%s: got %d and %q, want %q", command, code, text, want)
		}
	}
}
