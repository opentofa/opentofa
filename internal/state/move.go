// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

// movedName is the object that tells where a state went, for the computers that
// still look for it in its former bucket.
const movedName = "moved"

// ErrOccupied reports that a state would replace another one.
var ErrOccupied = errors.New("there is already another state: nothing was changed")

// ErrDeclined reports a move that was not agreed.
var ErrDeclined = errors.New("the state is not moved")

// AlreadyError reports a state that is already where, and as, it is wanted.
type AlreadyError struct{ where string }

func (e *AlreadyError) Error() string { return "the state is already " + e.where }

// Move moves the state of the configuration of a directory from where the last
// command had it to a bucket, or to this computer when it is nil. It returns the
// new store and where the state was. The former state is deleted once the new
// one has been read back. An interrupted move can be done again. The new state is in
// clear or encrypted, whatever the former one was. One that only changes this stays
// where it is. The history goes with the state, and gets the entry. Nothing is done unless
// the move is agreed, given where the state is; nil agrees.
func Move(configuration, keyFile string, bucket *Bucket, inClear bool, entry Entry, agreed func(former string) bool) (to *Store, former string, err error) {
	here := localFiles(filepath.Join(configuration, Directory))
	last, lastInClear, err := readPlace(here)
	if err != nil {
		return nil, "", err
	}
	if to, err = storeAt(configuration, keyFile, bucket); err != nil {
		return nil, "", err
	}
	// Whoever moves a state wants this one, even if it is in clear.
	to.inClear, to.trusted = inClear, true
	to.Describe(entry)
	if samePlace(last, bucket) {
		former, err = to.convertHere(agreed)
		return to, former, err
	}
	from, err := storeAt(configuration, keyFile, last)
	if err != nil {
		return nil, "", err
	}
	from.inClear, from.trusted = lastInClear, true
	if former = describe(last); agreed != nil && !agreed(former) {
		return nil, "", ErrDeclined
	}

	unlock, err := here.lock()
	if err != nil {
		return nil, "", err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	var ids []string
	for _, store := range []*Store{from, to} {
		b, ok := store.files.(*bucketFiles)
		if !ok {
			continue
		}
		b.direct = true
		if left, err := hasState(b.unsent()); err != nil {
			return nil, "", err
		} else if left {
			return nil, "", b.errUnsent()
		}
		err := b.take()
		var locked *LockedError
		if errors.As(err, &locked) && len(ids) > 0 && locked.ID == ids[0] {
			// Two names of the same place.
			return to, former, writePlace(here, bucket, lastInClear)
		}
		if err != nil {
			return nil, "", err
		}
		defer func() { err = errors.Join(err, b.release()) }()
		ids = append(ids, b.held.id)
	}

	found, err := hasState(from.files)
	if err != nil {
		return nil, "", err
	}
	if found {
		if err := copyState(from, to); err != nil {
			return nil, "", err
		}
		if from.readInClear() != inClear {
			former += ", " + formOf(!inClear)
		}
		check, err := storeAt(configuration, keyFile, bucket)
		if err != nil {
			return nil, "", err
		}
		check.inClear = inClear
		if err := compareStates(from, check); err != nil {
			return nil, "", err
		}
		if err := from.leave(describe(bucket)); err != nil {
			return nil, "", err
		}
	} else if _, err := to.Read(); err != nil {
		return nil, "", err
	} else if to.Converts() {
		// This computer did not know the state that is there.
		if err := to.Convert(); err != nil {
			return nil, "", err
		}
	}
	if err := writePlace(here, bucket, inClear); err != nil {
		return nil, "", err
	}
	for _, directory := range []string{contentsName, historyName} {
		names, err := from.files.list(directory)
		if err != nil {
			return nil, "", err
		}
		for _, name := range names {
			if err := from.files.remove(name); err != nil {
				return nil, "", err
			}
		}
	}
	return to, former, to.End(Done, nil)
}

// convertHere changes the form of a state that stays where it is, and tells what
// it was.
func (s *Store) convertHere(agreed func(former string) bool) (former string, err error) {
	where := describe(s.Bucket())
	if _, err := s.Read(); err != nil {
		return "", err
	}
	if !s.Converts() {
		return "", &AlreadyError{where}
	}
	if former = where + ", " + formOf(!s.inClear); agreed != nil && !agreed(former) {
		return "", ErrDeclined
	}
	unlock, err := s.Lock()
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	// Another command may have changed it before the lock.
	if _, err := s.Read(); err != nil {
		return "", err
	}
	if err := s.Convert(); err != nil {
		return "", err
	}
	return former, s.End(Done, nil)
}

func formOf(inClear bool) string {
	if inClear {
		return "in clear"
	}
	return "encrypted"
}

// readInClear tells whether the state that was read is in clear.
func (s *Store) readInClear() bool { return s.inClear != s.Converts() }

// withoutCopy returns a state as JSON, without what a copy changes.
func withoutCopy(state *State) ([]byte, error) {
	alone := *state
	alone.Serial, alone.Salt = 0, nil
	return json.Marshal(&alone)
}

func sameStates(a, b *State) (bool, error) {
	textA, errA := withoutCopy(a)
	textB, errB := withoutCopy(b)
	return bytes.Equal(textA, textB), errors.Join(errA, errB)
}

// eachContent calls a function with the contents that a state names and that are
// kept.
func (s *Store) eachContent(state *State, do func(digest string, content []byte) error) error {
	done := map[string]bool{}
	for _, resource := range state.Resources {
		for _, version := range resource.Versions {
			if done[version.SHA256] {
				continue
			}
			done[version.SHA256] = true
			content, err := s.Content(version.SHA256)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if err := do(version.SHA256, content); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyState copies a state and its contents to a store that has none, or that
// has the same one since an interrupted copy.
func copyState(from, to *Store) error {
	source, err := from.Read()
	if err != nil {
		return err
	}
	occupied, err := hasState(to.files)
	if err != nil {
		return err
	}
	if occupied {
		current, err := to.Read()
		if err != nil {
			return err
		}
		if same, err := sameStates(source, current); err != nil {
			return err
		} else if !same {
			return fmt.Errorf("%s: %w", to.files.path(fileName), ErrOccupied)
		}
	} else {
		to.salt = source.Salt
	}
	err = from.eachContent(source, func(_ string, content []byte) error {
		_, err := to.PutContent(content)
		return err
	})
	if err != nil {
		return err
	}
	if err := copyHistory(from, to); err != nil {
		return err
	}
	if occupied {
		return to.Convert()
	}
	to.serial = source.Serial
	copied := *source
	return to.Write(&copied)
}

// compareStates checks that a copy can be read and holds all of its source.
func compareStates(from, to *Store) error {
	source, errFrom := from.Read()
	copied, errTo := to.Read()
	if err := errors.Join(errFrom, errTo); err != nil {
		return err
	}
	same, err := sameStates(source, copied)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("%s is not as it was written: the former state is kept", to.files.path(fileName))
	}
	return from.eachContent(source, func(digest string, _ []byte) error {
		_, err := to.Content(digest)
		return err
	})
}

// leave deletes a state that was copied, and tells where it went.
func (s *Store) leave(destination string) error {
	if b, ok := s.files.(*bucketFiles); ok {
		text := []byte(destination)
		if !s.inClear {
			var err error
			if text, err = s.encrypt(text); err != nil {
				return err
			}
		}
		if err := b.write(movedName, text); err != nil {
			return err
		}
	}
	return errors.Join(s.files.remove(fileName), s.files.remove(clearName))
}

// gone returns the error of a state that went to another place, nil when there
// never was one.
func (b *bucketFiles) gone() error {
	if b.direct {
		return nil
	}
	sealed, _, err := b.get(movedName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	destination, err := b.store.openAny(movedName, sealed)
	if err != nil {
		return err
	}
	return fmt.Errorf("the state is no longer in %s: it was moved, and is now %s", b, destination)
}
