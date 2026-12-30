// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"sync"
)

// blocks are the outputs of several units that work at the same time. The lines of
// one stay together, after its title: what one writes while another one is shown
// waits for its turn.
type blocks struct {
	stdout, stderr io.Writer
	// ordered tells to show each unit only once those before it have ended.
	ordered bool
	// asks tells that the units ask before they change anything. One that did not yet is
	// not shown, so that its question comes just after its plan.
	asks bool
	// interrupted is closed when no answer is worth waiting for.
	interrupted <-chan struct{}

	// mutex protects what follows, and what the blocks hold.
	mutex sync.Mutex
	// free tells that nobody asks any more.
	free *sync.Cond
	list []*block
	// current is the block that is shown as it is written, last the one that was shown
	// last, and asking the one that waits for an answer. They are nil for none.
	current, last, asking *block
	// failed is why the outputs cannot be written any more.
	failed error
}

// block is the output of a unit.
type block struct {
	of     *blocks
	title  string
	pieces []piece
	// begun and ended tell whether the unit began, and has nothing more to write.
	// shown tells that its title was.
	begun, ended, shown bool
	// asked tells that it asked its question.
	asked bool
}

// piece is a text and whether it is for the errors.
type piece struct {
	isError bool
	text    []byte
}

func newBlocks(titles []string, ordered bool, interrupted <-chan struct{}, stdout, stderr io.Writer) *blocks {
	b := &blocks{stdout: stdout, stderr: stderr, ordered: ordered, interrupted: interrupted}
	b.free = sync.NewCond(&b.mutex)
	for _, title := range titles {
		b.list = append(b.list, &block{of: b, title: title})
	}
	return b
}

// blockWriter writes in a block what is for one of the outputs.
type blockWriter struct {
	*block
	isError bool
}

func (w blockWriter) Write(text []byte) (int, error) {
	w.of.mutex.Lock()
	defer w.of.mutex.Unlock()
	w.add(w.isError, text)
	w.of.next()
	if w.of.failed != nil {
		return 0, w.of.failed
	}
	return len(text), nil
}

func (b *block) add(isError bool, text []byte) {
	if last := len(b.pieces) - 1; last >= 0 && b.pieces[last].isError == isError {
		b.pieces[last].text = append(b.pieces[last].text, text...)
	} else {
		b.pieces = append(b.pieces, piece{isError, bytes.Clone(text)})
	}
}

// stdout and stderr return the outputs of the unit, with the colors of the real ones.
func (b *block) stdout() io.Writer {
	return ofUnit(like(b.of.stdout, blockWriter{b, false}), strings.TrimPrefix(b.title, "unit."))
}

func (b *block) stderr() io.Writer {
	return ofUnit(like(b.of.stderr, blockWriter{b, true}), strings.TrimPrefix(b.title, "unit."))
}

func like(output, w io.Writer) io.Writer {
	shown, ok := output.(screen)
	if !ok {
		return w
	}
	shown.Writer = w
	return shown
}

// begin tells that the unit begins.
func (b *block) begin() {
	b.of.mutex.Lock()
	defer b.of.mutex.Unlock()
	b.begun = true
	b.of.next()
}

// end tells that the unit has nothing more to write.
func (b *block) end() {
	b.of.mutex.Lock()
	defer b.of.mutex.Unlock()
	b.ended = true
	b.of.next()
}

// next shows what can be, and chooses which block is shown as it is written. The mutex
// must be locked.
func (b *blocks) next() {
	if b.asking != nil {
		b.asking.show(true)
		return
	}
	for {
		if b.current == nil {
			b.current = b.choose()
		}
		if b.current == nil {
			return
		}
		// The title comes first, before there is anything to show.
		b.current.show(b.current.ended)
		if !b.current.ended {
			return
		}
		b.current = nil
	}
}

// choose returns the next block to show: first those that ended, which hold nothing back.
func (b *blocks) choose() *block {
	for _, ended := range []bool{true, false} {
		for i, one := range b.list {
			if one.begun && one.ended == ended && (ended || one.asked || !b.asks) && (!one.shown || len(one.pieces) > 0) && !b.waits(i) {
				return one
			}
		}
	}
	return nil
}

func (b *blocks) waits(i int) bool {
	return b.ordered && slices.ContainsFunc(b.list[:i], func(before *block) bool { return !before.ended })
}

// show writes what the block holds, after its title when another one was shown last. A
// line that has no end yet stays there, unless all of it is wanted.
func (b *block) show(all bool) {
	if b.of.last != b {
		title := paint(b.of.stdout, bold, "== "+b.title+"\n")
		if b.of.last != nil {
			title = "\n" + title
		}
		b.of.write(b.of.stdout, []byte(title))
		b.of.last, b.shown = b, true
	}
	pieces := b.pieces
	b.pieces = nil
	for i, one := range pieces {
		if !all && i == len(pieces)-1 {
			end := bytes.LastIndexByte(one.text, '\n') + 1
			if end < len(one.text) {
				b.pieces = []piece{{one.isError, one.text[end:]}}
			}
			one.text = one.text[:end]
		}
		to := b.of.stdout
		if one.isError {
			to = b.of.stderr
		}
		b.of.write(to, one.text)
	}
}

func (b *blocks) write(to io.Writer, text []byte) {
	if len(text) == 0 || b.failed != nil {
		return
	}
	// The units have written the events.
	_, b.failed = quiet(to).Write(text)
}

// ask has the unit ask a question, which the function does, and returns the answer. The
// questions come one by one, and nothing else is shown until the answer. An
// interruption is a no.
func (b *block) ask(question func() bool) bool {
	b.of.mutex.Lock()
	for b.of.asking != nil {
		b.of.free.Wait()
	}
	if b.of.isInterrupted() || b.of.failed != nil {
		b.of.free.Signal()
		b.of.mutex.Unlock()
		return false
	}
	// What was done until now is known before the answer.
	for _, one := range b.of.list {
		if one.ended && len(one.pieces) > 0 {
			one.show(true)
		}
	}
	b.of.asking, b.of.current, b.asked = b, b, true
	b.show(true)
	b.of.mutex.Unlock()

	answer := make(chan bool, 1)
	go func() { answer <- question() }()
	agreed := false
	select {
	case agreed = <-answer:
	case <-b.of.interrupted:
	}
	b.of.mutex.Lock()
	defer b.of.mutex.Unlock()
	b.of.asking = nil
	b.of.free.Signal()
	b.of.next()
	return agreed
}

func (b *blocks) isInterrupted() bool {
	select {
	case <-b.interrupted:
		return true
	default:
		return false
	}
}

// flush shows all that is left, before the command ends in the middle of its work.
func (b *blocks) flush() {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	for _, one := range b.list {
		if len(one.pieces) > 0 {
			one.show(true)
		}
	}
}
