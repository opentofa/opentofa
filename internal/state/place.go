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
	return fmt.Sprintf("the state is %s, and the configuration wants it %s: move it with tofa init -migrate-state, put the former state block back, or start with the state that is there and leave this one, with tofa init -reconfigure", e.Found, e.Wanted)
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

// placeInfo is the content of the file of the place.
type placeInfo struct {
	Bucket
	// Clear tells that a command of this computer left the state in clear there.
	Clear bool `json:"clear,omitempty"`
}

// readPlace returns the bucket of the state, nil when it is on this computer, and
// whether this computer left it in clear there.
func readPlace(here localFiles) (bucket *Bucket, inClear bool, err error) {
	text, err := here.read(placeName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var info placeInfo
	if err := json.Unmarshal(text, &info); err != nil {
		return nil, false, fmt.Errorf("%s: %w", here.path(placeName), err)
	}
	return &info.Bucket, info.Clear, nil
}

func writePlace(here localFiles, bucket *Bucket, inClear bool) error {
	if bucket == nil {
		return here.remove(placeName)
	}
	text, err := json.Marshal(placeInfo{Bucket: *bucket, Clear: inClear})
	if err != nil {
		return err
	}
	return here.write(placeName, text)
}

// keepForm remembers the form of the state, once it is written: this computer can
// then encrypt a state in clear that it left in a bucket.
func (s *Store) keepForm() error {
	here := localFiles(s.dir)
	bucket, inClear, err := readPlace(here)
	if err != nil || bucket == nil || !samePlace(bucket, s.Bucket()) || inClear == s.inClear {
		return err
	}
	return writePlace(here, bucket, s.inClear)
}

func hasState(from files) (bool, error) {
	found, err := from.exists(fileName)
	if err == nil && !found {
		return from.exists(clearName)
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
	last, inClear, err := readPlace(here)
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
	if samePlace(last, bucket) {
		store.trusted = store.trusted || inClear
	} else {
		store.locked = func() error { return writePlace(here, bucket, false) }
	}
	return store, nil
}

// Reconfigure has the next commands use the place that the configuration gives to the state,
// whatever is there. The former state stays where it is, which is returned, and nothing uses it
// any more. It is empty when the place is the same one.
func Reconfigure(configuration, keyFile string, bucket *Bucket, inClear bool) (former string, err error) {
	var misplaced *MisplacedError
	if _, err := Open(configuration, keyFile, bucket); !errors.As(err, &misplaced) {
		return "", err
	}
	here := localFiles(filepath.Join(configuration, Directory))
	unlock, err := here.lock()
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	last, _, err := readPlace(here)
	if err != nil {
		return "", err
	}
	if last != nil {
		store, err := storeAt(configuration, keyFile, last)
		if err != nil {
			return "", err
		}
		b := store.files.(*bucketFiles)
		if left, err := hasState(b.unsent()); err != nil {
			return "", err
		} else if left {
			return "", b.errUnsent()
		}
	}
	return misplaced.Found, writePlace(here, bucket, inClear)
}
