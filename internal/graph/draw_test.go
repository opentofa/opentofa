// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package graph

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestDraw(t *testing.T) {
	group := func() *Group {
		return &Group{
			Nodes:  []*Node{{ID: "b", Name: "b", After: []string{"in", `a "\N"`, "in", "absent"}}, {ID: `a "\N"`, Name: `a "\N"`, Shape: "note"}},
			Groups: []*Group{{ID: "m", Name: "m", Nodes: []*Node{{ID: "in", Name: "in", After: []string{`a "\N"`}}}}},
		}
	}
	const want = `digraph {
  rankdir = "RL"
  node [shape = "box"]
  "a \"\\N\"" [label = "a \"\\N\"", shape = "note"]
  "b" [label = "b"]
  subgraph "cluster m" {
    label = "m"
    "in" [label = "in"]
  }
  "b" -> "a \"\\N\""
  "b" -> "in"
  "in" -> "a \"\\N\""
}
`
	other := group()
	slices.Reverse(other.Nodes)
	slices.Reverse(other.Nodes[1].After)
	for _, one := range []*Group{group(), other} {
		var got strings.Builder
		if err := one.Draw(&got); err != nil || got.String() != want {
			t.Errorf("got %v and:\n%s", err, got.String())
		}
	}

	within := group()
	within.Within("unit.web")
	var got strings.Builder
	if err := within.Draw(&got); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`"unit.web b" [label = "b"]`, `subgraph "cluster unit.web m" {`, `label = "m"`, `"unit.web b" -> "unit.web in"`,
	} {
		if !strings.Contains(got.String(), line) {
			t.Errorf("got no %s in:\n%s", line, got.String())
		}
	}
}

func TestFollowAndEnd(t *testing.T) {
	first, last := &Node{ID: "first", After: []string{"out"}}, &Node{ID: "last", After: []string{"first"}}
	group := &Group{Nodes: []*Node{last}, Groups: []*Group{{Nodes: []*Node{first}}}}
	end := &Node{ID: "end", After: []string{"out", "other"}}
	group.Follow([]string{"before"})
	group.End(end)
	for node, want := range map[*Node][]string{first: {"out", "before"}, last: {"first"}, end: {"other", "last"}} {
		if !slices.Equal(node.After, want) {
			t.Errorf("%s: got %q, want %q", node.ID, node.After, want)
		}
	}

	// Nothing is lost when the group is empty.
	empty, end := &Group{}, &Node{ID: "end", After: []string{"before"}}
	empty.Follow([]string{"before"})
	empty.End(end)
	if !slices.Equal(end.After, []string{"before"}) {
		t.Errorf("got %q", end.After)
	}
}

type full struct{}

var errFull = errors.New("no space left")

func (full) Write([]byte) (int, error) { return 0, errFull }

func TestDrawReportsAFailedWrite(t *testing.T) {
	if err := (&Group{}).Draw(full{}); !errors.Is(err, errFull) {
		t.Errorf("got %v", err)
	}
}

// TestKeep checks that what waited for a node that is removed waits for what this one did.
func TestKeep(t *testing.T) {
	group := &Group{Nodes: []*Node{{ID: "a"}, {ID: "b", After: []string{"a", "c"}}, {ID: "d", After: []string{"b"}}},
		Groups: []*Group{{ID: "in", Nodes: []*Node{{ID: "c", After: []string{"a"}}}}}}
	group.Keep(func(id string) bool { return id == "a" || id == "d" })
	if len(group.Nodes) != 2 || len(group.Groups) != 0 || !slices.Equal(group.Nodes[1].After, []string{"a"}) {
		t.Errorf("got %+v with %+v", group, group.Nodes[1])
	}
}
