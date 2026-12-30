// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/opentofa/opentofa/internal/logging"
)

// endings are what is done before a signal ends the command.
var endings struct {
	mutex sync.Mutex
	next  int
	list  map[int]func()
	// engines is the number of those that run: they end the command themselves,
	// after their providers.
	engines int
}

// notify sends the signals that end a command to a channel.
func notify(signals chan os.Signal) {
	for _, one := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		// A command in the background, or under nohup, goes on.
		if !signal.Ignored(one) {
			signal.Notify(signals, one)
		}
	}
}

// BeforeInterruption has a function called before a signal ends the command,
// until the returned function is called. A second signal ends the command at
// once.
func BeforeInterruption(do func()) (stop func()) {
	endings.mutex.Lock()
	id := endings.next
	endings.next++
	if endings.list == nil {
		endings.list = map[int]func(){}
	}
	endings.list[id] = do
	endings.mutex.Unlock()

	signals, done := make(chan os.Signal, 1), make(chan struct{})
	notify(signals)
	go func() {
		defer close(done)
		for received := range signals {
			endings.mutex.Lock()
			engines := endings.engines
			endings.mutex.Unlock()
			if engines == 0 {
				end(received)
			}
		}
	}()
	return func() {
		endings.mutex.Lock()
		delete(endings.list, id)
		endings.mutex.Unlock()
		signal.Stop(signals)
		close(signals)
		<-done
	}
}

// countEngine adds to the number of the engines that run.
func countEngine(added int) {
	endings.mutex.Lock()
	defer endings.mutex.Unlock()
	endings.engines += added
}

// end ends the command as the signal does, once all is done.
func end(received os.Signal) {
	logging.Info("command interrupted", "signal", received.String())
	signal.Reset(received)
	endings.mutex.Lock()
	list := slices.Collect(maps.Values(endings.list))
	endings.mutex.Unlock()
	for _, do := range list {
		do()
	}
	_ = syscall.Kill(os.Getpid(), received.(syscall.Signal))
	time.Sleep(time.Second)
}

// Hold keeps an interruption from ending a command that must first undo what it did.
// The first one only stops the changes, and the second one ends the command at once.
type Hold struct {
	signals chan os.Signal
	done    chan struct{}

	mutex   sync.Mutex
	engines map[*Engine]bool
	first   os.Signal
	undoing bool
}

// holding is the hold of the command, nil when it has none.
var holding atomic.Pointer[Hold]

// HoldInterruptions holds the interruptions until Release is called. It comes before
// the engines of the command, and shows a message when the first one comes.
func HoldInterruptions(message func()) *Hold {
	h := &Hold{signals: make(chan os.Signal, 2), done: make(chan struct{}), engines: map[*Engine]bool{}}
	// What is done before the end waits for this hold too.
	countEngine(1)
	holding.Store(h)
	notify(h.signals)
	go func() {
		defer close(h.done)
		first, ok := <-h.signals
		if !ok {
			return
		}
		h.mutex.Lock()
		h.first = first
		for engine := range h.engines {
			engine.interrupted.Store(!h.undoing)
		}
		h.mutex.Unlock()
		logging.Info("interruption held", "signal", first.String())
		message()
		second, ok := <-h.signals
		if !ok {
			return
		}
		h.mutex.Lock()
		list := slices.Collect(maps.Keys(h.engines))
		h.mutex.Unlock()
		for _, engine := range list {
			engine.cancel()
			engine.stop()
		}
		end(second)
	}()
	return h
}

// Interrupted tells whether the command must stop, once it has undone what it did.
func (h *Hold) Interrupted() bool {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.first != nil
}

// Undo tells that what follows undoes changes: the first interruption does not stop
// it. It returns what ends that.
func (h *Hold) Undo() (done func()) {
	set := func(undoing bool) {
		h.mutex.Lock()
		defer h.mutex.Unlock()
		h.undoing = undoing
	}
	set(true)
	return func() { set(false) }
}

// Release ends the hold, and the command as the signal does if it was interrupted.
func (h *Hold) Release() {
	signal.Stop(h.signals)
	close(h.signals)
	<-h.done
	holding.Store(nil)
	countEngine(-1)
	if h.first != nil {
		end(h.first)
	}
}

// add tells the hold that an engine runs.
func (h *Hold) add(engine *Engine) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.engines[engine] = true
	engine.interrupted.Store(h.first != nil && !h.undoing)
}

func (h *Hold) remove(engine *Engine) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	delete(h.engines, engine)
}
