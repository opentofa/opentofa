// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// TestMessagesCannotActOnTheTerminal shows what a provider or a machine wrote.
func TestMessagesCannotActOnTheTerminal(t *testing.T) {
	const hostile = "a\x1b]0;title\x07b\r\u202ec\x9b2J\u009b2J\n\tdé"
	diags := hcl.Diagnostics{{Severity: hcl.DiagError, Summary: hostile, Detail: hostile}}
	var reported, failed strings.Builder
	report(&reported, &config.Config{}, diags)
	failure(&failed, errors.New(hostile))
	for _, got := range []string{reported.String(), failed.String()} {
		if strings.ContainsAny(got, "\x1b\x07\r\u202e\u009b") || strings.Contains(got, "\x9b2J") || !strings.Contains(got, "dé") {
			t.Errorf("got %q", got)
		}
	}
	if want := "tofa: a\uFFFD]0;title\uFFFDb\uFFFD\uFFFDc\uFFFD2J\uFFFD2J\n\tdé\n"; failed.String() != want {
		t.Errorf("got %q, want %q", failed.String(), want)
	}
	if diags[0].Summary != hostile {
		t.Error("the diagnostics were changed")
	}
}
