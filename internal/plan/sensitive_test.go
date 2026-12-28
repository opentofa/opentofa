// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSensitiveContentIsNeverShown(t *testing.T) {
	l := newLab(t)
	secret := func(value string) []string {
		return []string{
			"variable \"password\" {\n  default = \"" + value + "\"\n  sensitive = true\n}\n",
			strings.Replace(l.file("a", "a", "X", ""), "\"X\"", "\"password=${var.password}\\n\"", 1),
		}
	}
	show := func(plan *Plan) {
		t.Helper()
		var text strings.Builder
		l.check(plan.Show(&text))
		for _, hidden := range []string{"hunter", "password=", "sha256"} {
			if strings.Contains(text.String(), hidden) {
				t.Errorf("got %q in:\n%s", hidden, text.String())
			}
		}
		if !plan.Empty() && !strings.Contains(text.String(), "is sensitive") && !strings.Contains(text.String(), "deleted") {
			t.Errorf("got no word about the change:\n%s", text.String())
		}
	}
	first := l.want([]string{"file.a: create"}, secret("hunter1")...)
	show(first)
	l.apply(first)

	second := l.want([]string{"file.a: update"}, secret("hunter2")...)
	show(second)
	l.apply(second)

	l.check(os.WriteFile(l.path("a"), []byte("password=hunter3\n"), 0o600))
	show(l.want([]string{"file.a: update"}, secret("hunter2")...))
	// The content stays hidden once it no longer comes from a variable, or is
	// no longer declared.
	show(l.want([]string{"file.a: update"}, l.file("a", "a", "public\n", "")))
	show(l.want([]string{"file.a: delete"}))
	l.check(errors.Join(os.Remove(l.path("a"))))
	show(l.want([]string{"file.a: create"}, secret("hunter2")...))
}

func TestSensitiveValueInShownArgument(t *testing.T) {
	l := newLab(t)
	_, diags := l.plan("variable \"p\" {\n  default = \"/hunter2\"\n  sensitive = true\n}\n",
		"resource \"file\" \"a\" {\n  host = host.me\n  path = var.p\n  content = \"\"\n}\n")
	wantDetail(t, diags, "cannot use a sensitive value")
}
