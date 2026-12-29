// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import "testing"

// LimitAnswers changes the size of the largest answer of a machine during a test.
func LimitAnswers(t *testing.T, size int) {
	former := maxAnswer
	maxAnswer = size
	t.Cleanup(func() { maxAnswer = former })
}
