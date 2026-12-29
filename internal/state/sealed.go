// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
)

// WriteSealed replaces a file by a text encrypted with the key of the states,
// which is created when there is none.
func WriteSealed(path, keyFile string, text []byte) (keyCreated bool, err error) {
	store := &Store{files: localFiles(filepath.Dir(path)), keyFile: keyFile}
	encrypted, err := store.encrypt(text)
	if err == nil {
		err = writeFile(path, encrypted)
	}
	return store.KeyCreated, err
}

// WriteClear replaces a file by a text in clear, that only its owner can read.
func WriteClear(path string, text []byte) error { return writeFile(path, text) }

// ReadSealed returns the text of a file that WriteSealed or WriteClear wrote, and
// whether it was encrypted: only the owners of the key can write such a file.
func ReadSealed(path, keyFile string) (text []byte, sealed bool, err error) {
	store := &Store{files: localFiles(filepath.Dir(path)), keyFile: keyFile}
	name := filepath.Base(path)
	text, err = store.files.read(name)
	if err != nil || !isSealed(text) {
		return text, false, err
	}
	text, err = store.open(name, text)
	return text, true, err
}

// Sum identifies the content of a state: it changes each time that the state is
// written.
func (s *State) Sum() (string, error) {
	text, err := json.Marshal(s)
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:]), err
}

// Bucket returns the bucket that keeps the state, nil when it is on this
// computer.
func (s *Store) Bucket() *Bucket {
	b, ok := s.files.(*bucketFiles)
	if !ok {
		return nil
	}
	bucket := b.Bucket
	return &bucket
}
