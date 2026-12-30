// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// written are blocks that write what they show, for the output or the errors, in one
// text.
func written(t *testing.T, ordered bool) (all *blocks, text *bytes.Buffer, interrupt chan struct{}) {
	t.Helper()
	text, interrupt = &bytes.Buffer{}, make(chan struct{})
	return newBlocks([]string{"unit.a", "unit.b", "unit.c"}, ordered, interrupt, text, text), text, interrupt
}

func say(t *testing.T, to io.Writer, text string) {
	t.Helper()
	if _, err := io.WriteString(to, text); err != nil {
		t.Fatal(err)
	}
}

func wantShown(t *testing.T, got *bytes.Buffer, want string) {
	t.Helper()
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestBlocksDoNotMixTheirLines(t *testing.T) {
	all, text, _ := written(t, false)
	a, b, c := all.list[0], all.list[1], all.list[2]
	b.begin()
	a.begin()
	c.begin()
	say(t, a.stdout(), "a1\n")
	say(t, b.stdout(), "b1\nb")
	wantShown(t, text, "== unit.b\nb1\n")
	say(t, c.stderr(), "c1\n")
	say(t, b.stderr(), "2")
	c.end()
	b.end()
	// The one that ended comes before the one that goes on.
	wantShown(t, text, "== unit.b\nb1\nb2\n== unit.c\nc1\n\n== unit.a\na1\n")
	say(t, a.stdout(), "a2\n")
	a.end()
	wantShown(t, text, "== unit.b\nb1\nb2\n== unit.c\nc1\n\n== unit.a\na1\na2\n")
}

func TestBlocksInOrder(t *testing.T) {
	all, text, _ := written(t, true)
	a, b, c := all.list[0], all.list[1], all.list[2]
	c.begin()
	say(t, c.stdout(), "c\n")
	c.end()
	a.begin()
	wantShown(t, text, "== unit.a\n")
	a.end()
	wantShown(t, text, "== unit.a\n")
	// It is never started.
	b.end()
	wantShown(t, text, "== unit.a\n\n== unit.c\nc\n")
}

func TestBlocksAskOneByOne(t *testing.T) {
	all, text, interrupt := written(t, false)
	a, b := all.list[0], all.list[1]
	a.begin()
	b.begin()
	say(t, a.stdout(), "a1\n")
	say(t, b.stdout(), "b1\n")
	if !b.ask(func() bool {
		say(t, b.stdout(), "sure? ")
		say(t, a.stdout(), "a2\n")
		wantShown(t, text, "== unit.a\na1\n\n== unit.b\nb1\nsure? ")
		return true
	}) {
		t.Error("got no, want the answer")
	}
	say(t, b.stdout(), "done\n")
	b.end()
	wantShown(t, text, "== unit.a\na1\n\n== unit.b\nb1\nsure? done\n\n== unit.a\na2\n")

	// An interruption does not wait for an answer.
	hung := make(chan struct{})
	defer close(hung)
	if a.ask(func() bool {
		close(interrupt)
		<-hung
		return true
	}) {
		t.Error("got yes after an interruption")
	}
	if a.ask(func() bool { return true }) {
		t.Error("got a question after an interruption")
	}
}

// TestBlocksAskAfterTheirPlan keeps the plan of a unit with its question.
func TestBlocksAskAfterTheirPlan(t *testing.T) {
	all, text, _ := written(t, false)
	all.asks = true
	a, b := all.list[0], all.list[1]
	a.begin()
	b.begin()
	say(t, a.stdout(), "plan of a\n")
	say(t, b.stdout(), "plan of b\n")
	wantShown(t, text, "")
	yes := func() bool { return true }
	b.ask(yes)
	b.end()
	a.ask(yes)
	say(t, a.stdout(), "done\n")
	wantShown(t, text, "== unit.b\nplan of b\n\n== unit.a\nplan of a\ndone\n")
}

// TestBlocksTellWhatIsDoneBeforeAQuestion shows the unit that ended while another one was
// shown before the next question.
func TestBlocksTellWhatIsDoneBeforeAQuestion(t *testing.T) {
	all, text, _ := written(t, false)
	a, b, c := all.list[0], all.list[1], all.list[2]
	a.begin()
	b.begin()
	say(t, a.stdout(), "a\n")
	say(t, b.stdout(), "b\n")
	b.end()
	c.begin()
	c.ask(func() bool {
		wantShown(t, text, "== unit.a\na\n\n== unit.b\nb\n\n== unit.c\n")
		return true
	})
}

func TestBlocksLeft(t *testing.T) {
	all, text, _ := written(t, false)
	a, b := all.list[0], all.list[1]
	a.begin()
	b.begin()
	say(t, b.stdout(), "b")
	all.flush()
	wantShown(t, text, "== unit.a\n\n== unit.b\nb")
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left") }

// TestBlocksThatCannotBeWritten keeps a unit from going on when nobody sees it.
func TestBlocksThatCannotBeWritten(t *testing.T) {
	all := newBlocks([]string{"unit.a"}, false, nil, fullDisk{}, fullDisk{})
	a := all.list[0]
	a.begin()
	if _, err := io.WriteString(a.stdout(), "a\n"); err == nil {
		t.Error("got no error")
	}
	if a.ask(func() bool { return true }) {
		t.Error("got a yes to a question that nobody saw")
	}
}

func TestBlocksKeepTheColors(t *testing.T) {
	all := newBlocks([]string{"unit.a"}, false, nil, screen{Writer: io.Discard, colors: true}, io.Discard)
	if a := all.list[0]; !colored(a.stdout()) || colored(a.stderr()) {
		t.Error("the outputs of a unit do not have the colors of those of the command")
	}
}
