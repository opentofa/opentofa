// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResourcesMoveToAModule(t *testing.T) {
	l := newLab(t)
	l.apply(l.want([]string{"file.site: create"}, l.file("site", "a", "hello", "")))

	dir := filepath.Join(l.configuration, "site")
	l.check(os.Mkdir(dir, 0o700))
	module := "variable \"host\" { type = host }\nvariable \"path\" {}\nvariable \"content\" {}\n" +
		"resource \"file\" \"site\" {\n  host = var.host\n  path = var.path\n  content = var.content\n}\n" +
		"action \"command\" \"count\" {\n  host = var.host\n  command = \"echo >> " + l.path("count") + "\"\n  triggered_by = [file.site]\n}\n"
	l.check(os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(module), 0o600))
	call := func(content string) string {
		return "module \"site\" {\n  source = \"./site\"\n  host = host.me\n  path = \"" + l.path("a") + "\"\n  content = \"" + content + "\"\n}\n"
	}
	l.apply(l.want([]string{"module.site.file.site: rename"}, call("hello")))
	l.wantNoFile("count")
	l.apply(l.want([]string{"module.site.file.site: update", "module.site.action.command.count: run"}, call("bye")))
	l.wantFile("a", "bye")
	l.wantFile("count", "\n")
	l.want(nil, call("bye"))
	l.apply(l.want([]string{"module.site.file.site: delete"}))
	l.wantNoFile("a")
}
