// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/state"
)

// configurationError is a mistake in the files of a configuration.
type configurationError struct {
	hcl.Diagnostics
	files map[string]*hcl.File
}

// keyFile returns the file of the key of the states.
func keyFile() (string, error) {
	if key := os.Getenv("TOFA_KEY_FILE"); key != "" {
		return key, nil
	}
	home, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "tofa", "key.txt"), nil
}

// place returns the bucket of the state of a configuration, nil when it is on
// this computer.
func place(dir string) (*state.Bucket, error) {
	backend, files, diags := config.ReadBackend(dir)
	if diags.HasErrors() {
		return nil, &configurationError{Diagnostics: diags, files: files}
	}
	return (*state.Bucket)(backend), nil
}

// placeOf returns the directory next to which the state of a configuration, or of
// a unit, is, and the bucket that has it, nil for this computer.
func placeOf(from source) (home string, bucket *state.Bucket, err error) {
	if from.stack != nil {
		if backend := from.stack.Backend; backend != nil {
			bucket = &state.Bucket{Bucket: backend.Bucket, Path: backend.Path + "/" + from.unit.Name, Region: backend.Region, Endpoint: backend.Endpoint}
		}
		return from.home, bucket, nil
	}
	bucket, err = place(from.dir)
	return from.dir, bucket, err
}

// store returns the state of a configuration, or of a unit, and the file of its
// key.
func store(from source) (*state.Store, string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, "", err
	}
	home, bucket, err := placeOf(from)
	if err != nil {
		return nil, "", err
	}
	saved, err := state.Open(home, key, bucket)
	return saved, key, err
}

// storeOf returns the state of what a command names: a configuration, or the unit
// of a stack.
func storeOf(from source) (*state.Store, error) {
	from, err := one(from)
	if err != nil {
		return nil, err
	}
	saved, _, err := store(from)
	return saved, err
}

// lock locks a state until the returned function is called, or a signal ends the
// command.
func lock(saved *state.Store, stderr io.Writer) (unlock func(), err error) {
	release, err := saved.Lock()
	if err != nil {
		return nil, err
	}
	stop := plan.BeforeInterruption(func() { _ = release() })
	return func() {
		stop()
		if err := release(); err != nil {
			failure(stderr, err)
		}
	}, nil
}

// remoteOutputs reads the outputs of the state of another configuration. It does
// not wait for its lock: a state is replaced at once.
func remoteOutputs(source *config.RemoteState) (map[string]*state.Output, error) {
	var saved *state.Store
	from := source.Directory
	if source.Backend != nil {
		key, err := keyFile()
		if err != nil {
			return nil, err
		}
		bucket := state.Bucket(*source.Backend)
		from = bucket.String()
		if saved, err = state.ReadBucket(key, bucket); err != nil {
			return nil, err
		}
	} else {
		var err error
		if saved, err = storeOf(newSource(source.Directory)); err != nil {
			return nil, err
		}
	}
	recorded, err := saved.Read()
	if err != nil {
		return nil, err
	}
	if recorded.Serial == 0 {
		return nil, fmt.Errorf("there is no state in %s: apply that configuration first", from)
	}
	return recorded.Outputs, nil
}
