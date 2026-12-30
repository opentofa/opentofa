// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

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

// place is where and how the state of a configuration is kept.
type place struct {
	// home is the directory next to which the state is, and bucket the one that has
	// it, nil for this computer.
	home   string
	bucket *state.Bucket
	// inClear tells that the state is not encrypted.
	inClear bool
}

// placeOf returns the place of the state of a configuration, in the workspace that is
// used, or of a unit.
func placeOf(from source) (place, error) {
	if from.stack != nil {
		if os.Getenv("TOFA_WORKSPACE") != "" && !from.isBase {
			return place{}, errStackWorkspace
		}
		var bucket *state.Bucket
		if backend := from.stack.Backend; backend != nil {
			bucket = &state.Bucket{Bucket: backend.Bucket, Path: backend.Path + "/" + from.unit.Name, Region: backend.Region, Endpoint: backend.Endpoint}
		}
		return place{from.home, bucket, from.stack.Clear}, nil
	}
	if _, err := os.Stat(from.dir); errors.Is(err, fs.ErrNotExist) {
		// The lock would create it.
		return place{}, fmt.Errorf("there is no %s: it is neither a directory nor a file", from.dir)
	}
	declared, files, diags := config.ReadBackend(from.dir)
	if diags.HasErrors() {
		return place{}, &configurationError{Diagnostics: diags, files: files}
	}
	at := place{from.dir, (*state.Bucket)(declared.Backend), declared.Clear}
	if from.isBase {
		return at, nil
	}
	name, err := workspaceOf(from.dir)
	if err != nil {
		return place{}, err
	}
	return at.in(name)
}

// store returns the state of a configuration, or of a unit, and the file of its
// key.
func store(from source) (*state.Store, string, error) {
	key, err := keyFile()
	if err != nil {
		return nil, "", err
	}
	at, err := placeOf(from)
	if err != nil {
		return nil, "", err
	}
	saved, err := at.open(key)
	return saved, key, err
}

func (p place) open(key string) (*state.Store, error) {
	saved, err := state.Open(p.home, key, p.bucket)
	if err == nil && p.inClear {
		saved.InClear()
	}
	return saved, err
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
	if viewOf(stderr).unlocked {
		_ = printTo(stderr, paint(stderr, yellow, "Warning:")+" the state is not locked: another command may change it at the same time.\n")
		return func() {}, saved.WithoutLock()
	}
	var release func() error
	err = whileLocked(stderr, func() (err error) {
		release, err = saved.Lock()
		return err
	})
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

// lockPause is the time between two tries to lock a state.
var lockPause = time.Second

// whileLocked tries something that needs the lock of a state, until the lock is free or the
// options want no more waiting.
func whileLocked(stderr io.Writer, try func() error) error {
	patience := viewOf(stderr).lockTimeout
	limit := time.Now().Add(patience)
	err := try()
	if errors.Is(err, state.ErrLocked) && patience > 0 {
		progress(stderr, "The state is locked: waiting for "+patience.String()+" at most.\n")
	}
	for errors.Is(err, state.ErrLocked) && time.Now().Before(limit) {
		time.Sleep(min(lockPause, time.Until(limit)))
		err = try()
	}
	return err
}

// remoteOutputs reads the outputs of the state of another configuration. It does
// not wait for its lock: a state is replaced at once.
func remoteOutputs(source *config.RemoteState) (map[string]*state.Output, error) {
	if source.Unit != "" {
		return nil, fmt.Errorf("unit.%s is in a stack, and this configuration is used on its own: name its stack, and its unit with -unit", source.Unit)
	}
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
		if source.Clear {
			saved.InClear()
		}
	} else {
		// The workspace that is used here is not one of that configuration.
		other := newSource(source.Directory)
		other.isBase = true
		var err error
		if saved, err = storeOf(other); err != nil {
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
