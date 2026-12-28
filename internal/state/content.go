// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// MaxVersions is the number of contents kept for a resource.
const MaxVersions = 10

const contentsName = "contents"

// Record puts a content first in the versions of the resource, unless it is
// already the last one applied, and forgets the oldest ones. An empty digest
// is the one of a resource without content.
func (r *Resource) Record(digest string, at time.Time) {
	if digest == "" || len(r.Versions) > 0 && r.Versions[0].SHA256 == digest {
		return
	}
	versions := append([]Version{{SHA256: digest, AppliedAt: at.UTC()}}, r.Versions...)
	r.Versions = versions[:min(len(versions), MaxVersions)]
}

// PutContent saves a content under its SHA-256 sum: the same content is
// saved once, whatever the number of resources. The store must be locked.
func (s *Store) PutContent(content []byte) (digest string, err error) {
	sum := sha256.Sum256(content)
	digest = hex.EncodeToString(sum[:])
	path, err := s.contentPath(digest)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err == nil {
		return digest, nil
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(content); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	encrypted, err := s.encrypt(compressed.Bytes())
	if err != nil {
		return "", err
	}
	return digest, writeFile(path, encrypted)
}

// Content returns a saved content. The error is fs.ErrNotExist when it is
// not kept any more.
func (s *Store) Content(digest string) (content []byte, err error) {
	path, err := s.contentPath(digest)
	if err != nil {
		return nil, err
	}
	s.mutex.Lock()
	compressed, err := s.decrypt(path)
	s.mutex.Unlock()
	if errors.Is(err, fs.ErrNotExist) {
		path = filepath.Join(s.dir, contentsName, digest)
		compressed, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	content, err = io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if sum := sha256.Sum256(content); hex.EncodeToString(sum[:]) != digest {
		return nil, fmt.Errorf("%s is damaged: its content does not match its name", path)
	}
	return content, nil
}

// encryptContents encrypts the contents of a state that was not encrypted.
// Those in clear are then deleted by Prune.
func (s *Store) encryptContents(state *State) error {
	if !s.clear {
		return nil
	}
	for _, resource := range state.Resources {
		for _, version := range resource.Versions {
			content, err := s.Content(version.SHA256)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := s.PutContent(content); err != nil {
				return err
			}
		}
	}
	return nil
}

// Prune deletes the contents that no version of the state names. The store
// must be locked.
func (s *Store) Prune(state *State) error {
	if s.clear {
		if err := s.Write(state); err != nil {
			return err
		}
	}
	kept := map[string]bool{}
	for _, resource := range state.Resources {
		for _, version := range resource.Versions {
			path, err := s.contentPath(version.SHA256)
			if err != nil {
				return err
			}
			kept[filepath.Base(path)] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, contentsName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !kept[entry.Name()] {
			if err := os.Remove(filepath.Join(s.dir, contentsName, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// contentPath returns the file of a content. Its name depends on a secret of
// the state: a digest in clear would let anyone check a guess.
func (s *Store) contentPath(digest string) (string, error) {
	salt, err := s.contentSalt()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte(digest))
	return filepath.Join(s.dir, contentsName, hex.EncodeToString(mac.Sum(nil))), nil
}

func (s *Store) contentSalt() ([]byte, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.salt == nil {
		salt := make([]byte, 32)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
		s.salt = salt
	}
	return s.salt, nil
}
