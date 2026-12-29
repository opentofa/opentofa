// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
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
