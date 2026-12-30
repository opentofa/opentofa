// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// environment sets the variables of the logs, and leaves nothing of the user.
func environment(t *testing.T, values map[string]string) {
	t.Helper()
	for _, one := range os.Environ() {
		if name, _, _ := strings.Cut(one, "="); strings.HasPrefix(name, LevelVariable) {
			t.Setenv(name, "")
		}
	}
	for name, value := range values {
		t.Setenv(name, value)
	}
}

// logged returns what a function logs.
func logged(t *testing.T, values map[string]string, do func()) string {
	t.Helper()
	environment(t, values)
	var stderr bytes.Buffer
	_, stop, err := Start(&stderr)
	if err != nil {
		t.Fatal(err)
	}
	do()
	stop()
	Info("too late")
	return stderr.String()
}

func everyLevel() {
	Trace("a trace")
	Debug("a debug")
	Info("an info")
}

func TestLevels(t *testing.T) {
	for level, want := range map[string]string{
		"trace": "a trace,a debug,an info", "DEBUG": "a debug,an info", "Info": "an info", "warn": "", "error": "", "off": "", "": "",
	} {
		t.Run(level, func(t *testing.T) {
			got := logged(t, map[string]string{LevelVariable: level}, everyLevel)
			var messages []string
			for line := range strings.Lines(got) {
				_, text, _ := strings.Cut(line, `msg="`)
				text, _, _ = strings.Cut(text, `"`)
				messages = append(messages, text)
			}
			if strings.Join(messages, ",") != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestText(t *testing.T) {
	got := logged(t, map[string]string{LevelVariable: "trace"}, func() {
		Trace("a\x1b[2Jb", "name", "\u009bc\nd\u202e", Failure(errors.New("no")), Failure(nil))
	})
	if !strings.HasPrefix(got, "time=2") || !strings.HasSuffix(got, ` level=TRACE msg="a\x1b[2Jb" from=core name="\u009bc\nd\u202e" error=no`+"\n") {
		t.Errorf("got %q", got)
	}
}

func TestJSON(t *testing.T) {
	name := "\x1b\u009b\u202e\U000e0001é\n"
	got := logged(t, map[string]string{LevelVariable: "trace", FormatVariable: "JSON"}, func() { Trace("a", "name", name) })
	if strings.ContainsAny(got, "\x1b\u009b\u202e\U000e0001") || strings.Count(got, "\n") != 1 {
		t.Errorf("got %q, with a character that acts on a terminal", got)
	}
	var found map[string]any
	if err := json.Unmarshal([]byte(got), &found); err != nil {
		t.Fatal(err)
	}
	if found["name"] != name || found["level"] != "TRACE" || found["from"] != "core" || found["msg"] != "a" {
		t.Errorf("got %v", found)
	}
}

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	for range 2 {
		if got := logged(t, map[string]string{LevelVariable: "info", FileVariable: path}, everyLevel); got != "" {
			t.Errorf("got %q, want nothing next to the messages", got)
		}
	}
	text, err := os.ReadFile(path)
	if err != nil || strings.Count(string(text), "an info") != 2 {
		t.Errorf("got %q and %v, want both logs", text, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode() != 0o600 {
		t.Errorf("got %v and %v, want a file that only its user reads", info.Mode(), err)
	}
}

func TestOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	environment(t, map[string]string{FileVariable: path, FormatVariable: "unknown"})
	var stderr bytes.Buffer
	messages, stop, err := Start(&stderr)
	if err != nil || messages != &stderr {
		t.Fatalf("got %v and %v, want the same output", messages, err)
	}
	defer stop()
	if Enabled(slog.LevelError) {
		t.Error("the logs are on")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want no file", err)
	}
}

func TestStartRefuses(t *testing.T) {
	for name, tt := range map[string]struct {
		values map[string]string
		want   string
	}{
		"level":  {map[string]string{LevelVariable: "json"}, `TOFA_LOG is "json": the levels are trace`},
		"format": {map[string]string{LevelVariable: "info", FormatVariable: "xml"}, `TOFA_LOG_FORMAT is "xml"`},
		"file":   {map[string]string{LevelVariable: "info", FileVariable: filepath.Join(t.TempDir(), "none", "log")}, "which TOFA_LOG_FILE asks for"},
	} {
		t.Run(name, func(t *testing.T) {
			environment(t, tt.values)
			if _, _, err := Start(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestMessagesOfTheCommand writes messages and logs at the same time to an output
// that does not accept it.
func TestMessagesOfTheCommand(t *testing.T) {
	environment(t, map[string]string{LevelVariable: "info"})
	var stderr bytes.Buffer
	messages, stop, err := Start(&stderr)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() { Info("a log") })
		group.Go(func() { _, _ = fmt.Fprintln(messages, "a message") })
	}
	group.Wait()
	stop()
	_, _ = fmt.Fprintln(messages, "a message")
	if got := stderr.String(); strings.Count(got, `msg="a log" from=core`+"\n") != 20 || strings.Count(got, "a message\n") != 21 {
		t.Errorf("got %q", got)
	}
}
