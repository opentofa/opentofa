// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"strings"
	"testing"
	"time"
)

func TestHealthCheckTriesOnce(t *testing.T) {
	check, ok := LookupAction(HealthCheckType)
	if !ok {
		t.Fatal("there is no health check")
	}
	if err := check.Run(map[string]string{"command": "true"}); err != nil {
		t.Error(err)
	}
	started := time.Now()
	if err := check.Run(map[string]string{"command": "echo not yet >&2; exit 3", "tries": "5"}); err == nil || !strings.Contains(err.Error(), "not yet") {
		t.Errorf("got %v, want what the command wrote", err)
	}
	if err := check.Run(map[string]string{"command": "exec sleep 30", "timeout": "1"}); err == nil || !strings.Contains(err.Error(), "stopped after 1s") {
		t.Errorf("got %v, want the end of the command", err)
	}
	if lasted := time.Since(started); lasted > 10*time.Second {
		t.Errorf("lasted %s", lasted)
	}
}

func TestTriesOfAHealthCheck(t *testing.T) {
	for _, tt := range []struct {
		arguments map[string]string
		want      Tries
	}{
		{nil, Tries{0, time.Second, time.Minute}},
		{map[string]string{"tries": "3", "delay": "10", "timeout": "90"}, Tries{3, 10 * time.Second, 90 * time.Second}},
	} {
		if got := (HealthCheck{}).Tries(tt.arguments); got != tt.want {
			t.Errorf("%v: got %+v, want %+v", tt.arguments, got, tt.want)
		}
	}
	for name, argument := range (HealthCheck{}).Arguments() {
		if name != "command" && (argument.Check("0") == "" || argument.Check("-1") == "" || argument.Check("1") != "") {
			t.Errorf("%s: want 1 or more", name)
		}
	}
}
