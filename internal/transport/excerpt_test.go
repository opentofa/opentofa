// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package transport

import (
	"strings"
	"testing"
)

func TestExcerpt(t *testing.T) {
	const trace = `{"@level":"trace","@message":"the password is hunter2","@module":"sdk"}` + "\n"
	long := strings.Repeat("goroutine\n", 100)
	for _, tt := range []struct{ name, text, want string }{
		{"logs", trace + "one\n" + trace + "two\n" + trace, "one\ntwo"},
		{"error in the logs", trace + `{"@level":"error","@message":"no space left"}` + "\n", "no space left"},
		{"broken log", `{"@level":"tra` + "\nreason", "reason"},
		{"only logs", trace, ""},
		{"crash", "before\n" + trace + "panic: a crash\n" + trace + long, "panic: a crash\n" + strings.Repeat("goroutine\n", 19) + "..."},
	} {
		if got := excerpt(tt.text); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
