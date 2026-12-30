// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

//go:build !linux

package resource

import "errors"

var errNoSystem = errors.New("a system is only installed on Linux")

// ReadKnown is only possible on Linux.
func (System) ReadKnown(string, string, *Object, map[string]string) (*Object, error) {
	return nil, errNoSystem
}

// WriteKnown is only possible on Linux.
func (System) WriteKnown(string, *Object, map[string]string) (map[string]string, error) {
	return nil, errNoSystem
}

// Restart is only possible on Linux.
func (System) Restart(string, map[string]string) error { return errNoSystem }

func onLiveSystem() (bool, error) { return false, nil }
