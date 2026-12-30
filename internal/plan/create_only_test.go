// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"os"
	"testing"
)

func TestCreateOnly(t *testing.T) {
	l := newLab(t)
	const only = "create_only = true\n"
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "first", only)))
	// Neither a change of the declaration nor one of the machine is a change.
	l.want(nil, l.file("a", "a", "second", only))
	l.overwrite("changed by a program")
	l.apply(l.want(nil, l.file("a", "a", "second", only)))
	l.wantFile("a", "changed by a program")
	l.want([]string{"file.renamed: rename"}, l.file("renamed", "a", "second", only))
	l.want([]string{"file.a: update"}, l.file("a", "a", "second", ""))

	l.check(os.Remove(l.path("a")))
	l.apply(l.want([]string{"file.a: create"}, l.file("a", "a", "second", only)))
	l.wantFile("a", "second")
	l.apply(l.want([]string{"file.a: delete"}))
	l.wantNoFile("a")
}

func TestCreateOnlyLeavesWhatWasThere(t *testing.T) {
	l := newLab(t)
	l.overwrite("there before")
	plan := l.want([]string{"file.a: adopt"}, l.file("a", "a", "declared", "create_only = true\n"))
	l.wantShown(plan, "it is left as it is")
	l.apply(plan)
	l.wantFile("a", "there before")
	l.want(nil, l.file("a", "a", "declared", "create_only = true\n"))
}
