// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// loop declares a file for each key.
func (l *lab) loop(keys string) string {
	return fmt.Sprintf("resource \"file\" \"a\" {\n  for_each = toset(%s)\n  host = host.me\n  path = \"%s/${each.key}\"\n  content = each.key\n}\n", keys, l.files)
}

func TestLoopInstancesAreIndependent(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{`file.a["x"]: create`, `file.a["y"]: create`}, l.loop(`["x", "y"]`)))
	l.wantFile("y", "y")
	l.apply(l.want([]string{`file.a["z"]: create`, `file.a["x"]: delete`}, l.loop(`["y", "z"]`)))
	l.wantFile("y", "y")
	if _, err := os.Stat(l.path("x")); err == nil {
		t.Error("the file of the removed key is still there")
	}
	l.want(nil, l.loop(`["y", "z"]`))
}

func TestBlockBecomesLoop(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "x", "x", "")))
	l.apply(l.want([]string{`file.a["x"]: rename`}, l.loop(`["x"]`)))
	l.want(nil, l.loop(`["x"]`))
	l.apply(l.want([]string{"file.a: rename"}, l.file("a", "x", "x", "")))
}

func TestActionOfEachInstance(t *testing.T) {
	l := newLab(t)
	action := "action \"command\" \"log\" {\n  for_each = toset([\"x\", \"y\"])\n  host = host.me\n" +
		"  command = \"echo ${each.key} >> " + l.path("log") + "\"\n  triggered_by = [file.a[each.key]]\n}\n"
	l.apply(l.want([]string{`file.a["x"]: create`, `file.a["y"]: create`, `action.command.log["x"]: run`, `action.command.log["y"]: run`},
		l.loop(`["x", "y"]`), action))
	l.wantFile("log", "x\ny\n")
	l.apply(l.want([]string{`file.a["y"]: update`, `action.command.log["y"]: run`},
		strings.Replace(l.loop(`["x", "y"]`), "content = each.key", `content = each.key == "x" ? "x" : "new"`, 1), action))
	l.wantFile("log", "x\ny\ny\n")
}

func TestUndeterminedLoopIsRefused(t *testing.T) {
	for _, block := range []string{`resource "file" "a"`, `action "command" "a"`} {
		l := newLab(t)
		_, diags := l.plan("variable \"n\" {}\n" + block + " {\n  count = var.n\n  host = host.me\n  " +
			map[bool]string{true: "path = \"/a\"\n  content = \"\"", false: "command = \"true\""}[strings.HasPrefix(block, "resource")] + "\n}\n")
		if !diags.HasErrors() || !strings.Contains(diags.Error(), "a variable that has no value") {
			t.Errorf("%s: got %v, want an unknown value", block, diags)
		}
	}
}
