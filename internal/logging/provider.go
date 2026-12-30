// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// maxLine is the longest line kept of a provider, which may run on a machine that
// nobody trusts.
const maxLine = 1 << 20

// providers gets the logs of the providers, nil when they are off.
var providers atomic.Pointer[slog.Logger]

// ProviderEnvironment returns the variables that ask a provider for its logs, empty
// when they are off. TF_LOG is the one that the providers know: most of them write
// everything without it, but some only add details for its level.
func ProviderEnvironment() []string {
	logger := providers.Load()
	if logger == nil {
		return nil
	}
	for _, name := range []string{"TRACE", "DEBUG", "INFO", "WARN"} {
		if logger.Enabled(context.Background(), levels[name]) {
			return []string{"TF_LOG=" + name}
		}
	}
	return []string{"TF_LOG=ERROR"}
}

// ProviderWriter returns what logs the lines that a provider writes about its work,
// with details that tell which one it is. It is nil when these logs are off.
func ProviderWriter(details ...any) io.WriteCloser {
	logger := providers.Load()
	if logger == nil {
		return nil
	}
	return &lines{logger: logger.With(details...)}
}

// lines logs each line that is written.
type lines struct {
	logger *slog.Logger

	mutex sync.Mutex
	// rest is the start of a line that has no end yet, and cut tells that it is too
	// long: what follows is left out.
	rest []byte
	cut  bool
	// crashed tells that the provider writes why it crashes.
	crashed bool
}

func (l *lines) Write(text []byte) (int, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	for left := text; len(left) > 0; {
		part, after, ended := bytes.Cut(left, []byte("\n"))
		left = after
		if room := maxLine - len(l.rest); len(part) > room {
			part, l.cut = part[:room], true
		}
		l.rest = append(l.rest, part...)
		if ended {
			l.end()
		}
	}
	return len(text), nil
}

// Close logs the last line, which may have no end.
func (l *lines) Close() error {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.end()
	return nil
}

func (l *lines) end() {
	line, cut := bytes.TrimSuffix(l.rest, []byte("\r")), l.cut
	l.rest, l.cut = nil, false
	if len(line) == 0 || !cut && l.structured(line) {
		return
	}
	level, message := l.plain(string(line))
	if cut {
		message += "..."
	}
	l.logger.Log(context.Background(), level, message)
}

// structured logs a line that the library of the providers wrote, as in
// {"@level":"debug","@message":"...","name":"value"}. It is false for another one.
func (l *lines) structured(line []byte) bool {
	if line[0] != '{' {
		return false
	}
	fields := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(line))
	// A large number stays as it is.
	decoder.UseNumber()
	if decoder.Decode(&fields) != nil {
		return false
	}
	message, ok := fields["@message"].(string)
	if !ok {
		return false
	}
	name, _ := fields["@level"].(string)
	level, ok := levels[strings.ToUpper(name)]
	if !ok || level == levelOff {
		level = slog.LevelDebug
	}
	if !l.logger.Enabled(context.Background(), level) {
		return true
	}
	delete(fields, "@message")
	delete(fields, "@level")
	// In a group, no name can pass for one of tofa.
	var all []any
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		all = append(all, slog.Any(strings.TrimPrefix(name, "@"), fields[name]))
	}
	l.logger.Log(context.Background(), level, message, slog.Group("fields", all...))
	return true
}

// tagged matches the lines of the usual library of Go, whose level is a word.
var tagged = regexp.MustCompile(`^(?:\d{4}/\d\d/\d\d \d\d:\d\d:\d\d )?\[(TRACE|DEBUG|INFO|WARN|ERROR)\] *`)

// plain returns the level and the message of another line.
func (l *lines) plain(line string) (slog.Level, string) {
	if found := tagged.FindStringSubmatch(line); found != nil {
		return levels[found[1]], line[len(found[0]):]
	}
	l.crashed = l.crashed || strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: ")
	if l.crashed {
		return slog.LevelError, line
	}
	return slog.LevelDebug, line
}
