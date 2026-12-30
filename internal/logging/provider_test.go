// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package logging

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func TestLinesOfAProvider(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"structured":     {`{"@level":"info","@message":"a\u001b[2J","@module":"m","level":"off","n":12345678901,"@timestamp":"now"}`, `level=INFO msg="a\x1b[2J" from=provider provider=p fields.module=m fields.timestamp=now fields.level=off fields.n=12345678901`},
		"unknown level":  {`{"@level":"loud","@message":"a"}`, `level=DEBUG msg=a from=provider provider=p`},
		"other document": {`{"a":1}`, `level=DEBUG msg="{\"a\":1}" from=provider provider=p`},
		"tagged":         {"2026/12/29 10:00:00 [WARN] a", `level=WARN msg=a from=provider provider=p`},
		"plain":          {"a\r", `level=DEBUG msg=a from=provider provider=p`},
		"empty":          {"", ""},
		"too detailed":   {`{"@level":"trace","@message":"a"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := logged(t, map[string]string{ProviderVariable: "debug"}, func() {
				to := ProviderWriter("provider", "p")
				// The parts are not those of the lines.
				for _, part := range strings.SplitAfter(tt.text+"\n", "a") {
					_, _ = io.WriteString(to, part)
				}
			})
			_, got, _ = strings.Cut(strings.TrimSuffix(got, "\n"), " ")
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestCrashOfAProvider(t *testing.T) {
	got := logged(t, map[string]string{ProviderVariable: "error"}, func() {
		to := ProviderWriter()
		_, _ = io.WriteString(to, "before\npanic: no\n\ngoroutine 1")
		_ = to.Close()
	})
	if strings.Contains(got, "before") || strings.Count(got, "level=ERROR") != 2 || !strings.Contains(got, `msg="goroutine 1"`) {
		t.Errorf("got %q, want the crash", got)
	}
}

func TestEndlessLineOfAProvider(t *testing.T) {
	got := logged(t, map[string]string{ProviderVariable: "trace"}, func() {
		to := ProviderWriter()
		for range 40 {
			_, _ = to.Write(make([]byte, maxLine/10))
		}
		if kept := len(to.(*lines).rest); kept != maxLine {
			t.Errorf("got %d bytes in memory, want %d", kept, maxLine)
		}
		_, _ = io.WriteString(to, "\nnext\n")
	})
	if strings.Count(got, "\n") != 2 || !strings.Contains(got, `..." from=provider`) || !strings.Contains(got, "msg=next ") {
		t.Errorf("got %d bytes, want the start of the line and the next one", len(got))
	}
}

func TestSeparateLevels(t *testing.T) {
	for name, tt := range map[string]struct {
		values      map[string]string
		core        bool
		environment []string
	}{
		"both":          {map[string]string{LevelVariable: "debug"}, true, []string{"TF_LOG=DEBUG"}},
		"core only":     {map[string]string{CoreVariable: "debug"}, true, nil},
		"provider only": {map[string]string{ProviderVariable: "error"}, false, []string{"TF_LOG=ERROR"}},
		"less of one":   {map[string]string{LevelVariable: "trace", CoreVariable: "warn"}, false, []string{"TF_LOG=TRACE"}},
		"without one":   {map[string]string{LevelVariable: "trace", ProviderVariable: "off"}, true, nil},
		"none":          {nil, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			logged(t, tt.values, func() {
				if Enabled(slog.LevelDebug) != tt.core {
					t.Errorf("got %t for tofa, want %t", !tt.core, tt.core)
				}
				if got := ProviderEnvironment(); !slices.Equal(got, tt.environment) {
					t.Errorf("got %q, want %q", got, tt.environment)
				}
				if on := ProviderWriter() != nil; on != (tt.environment != nil) {
					t.Errorf("got %t for the providers, want %t", on, !on)
				}
			})
		})
	}
	environment(t, map[string]string{ProviderVariable: "loud"})
	if _, _, err := Start(io.Discard); err == nil || !strings.Contains(err.Error(), "TOFA_LOG_PROVIDER is") {
		t.Errorf("got %v", err)
	}
}
