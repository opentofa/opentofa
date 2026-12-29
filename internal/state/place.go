// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

// placeName is the file that tells in which bucket the state of a configuration
// is. There is none when the state is on this computer.
const placeName = "bucket.json"

// MisplacedError reports a state that is not where the configuration tells.
type MisplacedError struct{ Found, Wanted string }

func (e *MisplacedError) Error() string {
	return fmt.Sprintf("the state is %s, and the configuration wants it %s: move it with tofa init -migrate-state, or put the former state block back", e.Found, e.Wanted)
}

// describe tells where a state is.
func describe(bucket *Bucket) string {
	if bucket == nil {
		return "on this computer"
	}
	return "in " + bucket.String()
}

func samePlace(a, b *Bucket) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// readPlace returns the bucket of the state, nil when it is on this computer.
func readPlace(here localFiles) (*Bucket, error) {
	text, err := here.read(placeName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	bucket := &Bucket{}
	if err := json.Unmarshal(text, bucket); err != nil {
		return nil, fmt.Errorf("%s: %w", here.path(placeName), err)
	}
	return bucket, nil
}

func writePlace(here localFiles, bucket *Bucket) error {
	if bucket == nil {
		return here.remove(placeName)
	}
	text, err := json.Marshal(bucket)
	if err != nil {
		return err
	}
	return here.write(placeName, text)
}

func hasState(from files) (bool, error) {
	found, err := from.exists(fileName)
	if here, ok := from.(localFiles); ok && err == nil && !found {
		return here.exists(clearName)
	}
	return found, err
}

// storeAt returns the store of a state, in a bucket or on this computer when
// it is nil.
func storeAt(configuration, keyFile string, bucket *Bucket) (*Store, error) {
	if bucket == nil {
		return NewStore(configuration, keyFile), nil
	}
	return NewBucketStore(configuration, keyFile, *bucket)
}

// Open returns the store of the configuration of a directory, whose state is in
// a bucket, or on this computer when it is nil. The error is a MisplacedError
// when the last command had it somewhere else.
func Open(configuration, keyFile string, bucket *Bucket) (*Store, error) {
	here := localFiles(filepath.Join(configuration, Directory))
	last, err := readPlace(here)
	if err != nil {
		return nil, err
	}
	misplaced := !samePlace(last, bucket)
	if misplaced && last == nil {
		// Nothing tells that the state of a new copy of the configuration is not
		// in the bucket, unless there is one here.
		if misplaced, err = hasState(here); err != nil {
			return nil, err
		}
	}
	if misplaced {
		return nil, &MisplacedError{Found: describe(last), Wanted: describe(bucket)}
	}
	store, err := storeAt(configuration, keyFile, bucket)
	if err != nil {
		return nil, err
	}
	if !samePlace(last, bucket) {
		store.locked = func() error { return writePlace(here, bucket) }
	}
	return store, nil
}
