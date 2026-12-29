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

// store returns the store of the state of a configuration, and the file of its
// key.
func store(dir string) (*state.Store, string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, "", err
	}
	bucket, err := place(dir)
	if err != nil {
		return nil, "", err
	}
	saved, err := state.Open(dir, key, bucket)
	return saved, key, err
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
		if saved, _, err = store(source.Directory); err != nil {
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
