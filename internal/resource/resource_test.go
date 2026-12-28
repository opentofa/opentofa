// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import "testing"

func TestDigest(t *testing.T) {
	const want = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got := (&Object{Content: []byte("hello")}).Digest(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
