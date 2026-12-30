// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"testing"
	"time"
)

// SaveProgressEvery changes the time between two writes of the entry of a command that
// runs, until the end of the test.
func SaveProgressEvery(t *testing.T, wait time.Duration) {
	former := progressEvery
	progressEvery = wait
	t.Cleanup(func() { progressEvery = former })
}
