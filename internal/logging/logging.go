// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package logging writes the detailed logs that the environment asks for. They
// are off otherwise. A log has the names of what tofa works on, and never its
// values: those who write one leave out what may be a secret.
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf16"
)

// The variables of the environment.
const (
	// LevelVariable asks for the logs from a level.
	LevelVariable = "TOFA_LOG"
	// CoreVariable and ProviderVariable are the levels of the logs of tofa itself and of
	// the providers, when they are not the one of LevelVariable.
	CoreVariable     = "TOFA_LOG_CORE"
	ProviderVariable = "TOFA_LOG_PROVIDER"
	// FileVariable names the file that gets the logs, instead of the error output.
	FileVariable = "TOFA_LOG_FILE"
	// FormatVariable is their format, text or json.
	FormatVariable = "TOFA_LOG_FORMAT"
)

const (
	// LevelTrace is below the levels of slog.
	LevelTrace = slog.LevelDebug - 4
	// levelOff is above any level.
	levelOff = slog.Level(math.MaxInt)
)

var levels = map[string]slog.Level{
	"OFF":   levelOff,
	"TRACE": LevelTrace, "DEBUG": slog.LevelDebug, "INFO": slog.LevelInfo, "WARN": slog.LevelWarn, "ERROR": slog.LevelError,
}

// core gets the logs of tofa.
var core atomic.Pointer[slog.Logger]

func init() { core.Store(slog.New(slog.DiscardHandler)) }

// Start starts the logs that the environment asks for, until stop is called. The
// command then writes its errors to the returned writer: the logs, which come at any
// time, may go there too.
func Start(stderr io.Writer) (messages io.Writer, stop func(), err error) {
	level, err := readLevel(LevelVariable, levelOff)
	if err != nil {
		return stderr, nil, err
	}
	coreLevel, err := readLevel(CoreVariable, level)
	if err != nil {
		return stderr, nil, err
	}
	providerLevel, err := readLevel(ProviderVariable, level)
	if err != nil {
		return stderr, nil, err
	}
	if coreLevel == levelOff && providerLevel == levelOff {
		return stderr, func() {}, nil
	}
	format := strings.ToLower(os.Getenv(FormatVariable))
	if format != "" && format != "text" && format != "json" {
		return stderr, nil, fmt.Errorf("%s is %q: the formats are text and json", FormatVariable, format)
	}
	out := &output{to: stderr}
	if path := os.Getenv(FileVariable); path != "" {
		// The logs of several commands follow each other.
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return stderr, nil, fmt.Errorf("cannot write the logs, which %s asks for: %w", FileVariable, err)
		}
		out.to, out.file = file, file
	} else if _, ok := stderr.(*os.File); !ok {
		// Unlike a file, it may not accept two writes at the same time.
		stderr = &shared{out}
	}
	core.Store(slog.New(handler(out, format, coreLevel)).With("from", "core"))
	if providerLevel != levelOff {
		providers.Store(slog.New(handler(out, format, providerLevel)).With("from", "provider"))
	}
	return stderr, func() {
		providers.Store(nil)
		core.Store(slog.New(slog.DiscardHandler))
		out.close()
	}, nil
}

// readLevel returns the level of a variable, or another one when it is empty.
func readLevel(variable string, otherwise slog.Level) (slog.Level, error) {
	text := os.Getenv(variable)
	if text == "" {
		return otherwise, nil
	}
	level, ok := levels[strings.ToUpper(text)]
	if !ok {
		return levelOff, fmt.Errorf("%s is %q: the levels are trace, debug, info, warn, error and off", variable, text)
	}
	return level, nil
}

// handler returns what writes the logs from a level. Both formats have one line for
// each log, without any character that acts on a terminal.
func handler(out io.Writer, format string, level slog.Level) slog.Handler {
	options := &slog.HandlerOptions{Level: level, ReplaceAttr: replace}
	if format == "json" {
		return slog.NewJSONHandler(escaped{out}, options)
	}
	// It quotes what cannot be printed.
	return slog.NewTextHandler(out, options)
}

// replace writes the time and the level.
func replace(groups []string, one slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return one
	}
	switch value := one.Value.Any().(type) {
	case time.Time:
		one.Value = slog.StringValue(value.Format("2006-01-02T15:04:05.000Z07:00"))
	case slog.Level:
		if value == LevelTrace {
			one.Value = slog.StringValue("TRACE")
		}
	}
	return one
}

// output is where the logs go.
type output struct {
	mutex sync.Mutex
	to    io.Writer
	// file is closed at the end, nil for none.
	file   io.Closer
	closed bool
}

func (o *output) Write(line []byte) (int, error) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.closed {
		return 0, errors.New("the logs are closed")
	}
	return o.to.Write(line)
}

func (o *output) close() {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	o.closed = true
	if o.file != nil {
		_ = o.file.Close()
	}
}

// shared writes the messages of the command where the logs go.
type shared struct{ logs *output }

func (s *shared) Write(text []byte) (int, error) {
	s.logs.mutex.Lock()
	defer s.logs.mutex.Unlock()
	return s.logs.to.Write(text)
}

// escaped writes a line of JSON whose characters can all be printed.
type escaped struct{ to io.Writer }

func (e escaped) Write(line []byte) (int, error) {
	odd := func(r rune) bool { return r != '\n' && !unicode.IsPrint(r) }
	if !strings.ContainsFunc(string(line), odd) {
		return e.to.Write(line)
	}
	var text strings.Builder
	for _, r := range string(line) {
		if !odd(r) {
			text.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&text, `\u%04x`, unit)
		}
	}
	if _, err := io.WriteString(e.to, text.String()); err != nil {
		return 0, err
	}
	return len(line), nil
}

// Enabled tells whether the logs of tofa have a level: some details take time to
// gather.
func Enabled(level slog.Level) bool { return core.Load().Enabled(context.Background(), level) }

// Trace logs a step, with names and values in turn.
func Trace(message string, details ...any) {
	core.Load().Log(context.Background(), LevelTrace, message, details...)
}

// Debug logs what helps to understand a problem.
func Debug(message string, details ...any) { core.Load().Debug(message, details...) }

// Info logs a main step of the command.
func Info(message string, details ...any) { core.Load().Info(message, details...) }

// Since is the detail that tells how long something took.
func Since(start time.Time) slog.Attr {
	return slog.Float64("seconds", math.Round(time.Since(start).Seconds()*1e4)/1e4)
}

// Failure is the detail that tells why something failed. It is left out without an
// error.
func Failure(err error) slog.Attr {
	if err == nil {
		return slog.Attr{}
	}
	return slog.String("error", err.Error())
}
