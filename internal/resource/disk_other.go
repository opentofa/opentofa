// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

//go:build !linux

package resource

import "errors"

const rootKind = linuxKind

var errNoDisk = errors.New("a disk is only prepared on Linux")

// ReadKnown is only possible on Linux.
func (Disk) ReadKnown(string, string, *Object, map[string]string) (*Object, error) {
	return nil, errNoDisk
}

// WriteKnown is only possible on Linux.
func (Disk) WriteKnown(string, *Object, map[string]string) (map[string]string, error) {
	return nil, errNoDisk
}
