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
	name, _, err := s.contentNames(digest)
	if err != nil {
		return "", err
	}
	if exists, err := s.files.exists(name); err != nil || exists {
		return digest, err
	}
	if s.inClear {
		return digest, s.files.write(name, content)
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(content); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	encrypted, err := s.encrypt(compressed.Bytes())
	if err != nil {
		return "", err
	}
	return digest, s.files.write(name, encrypted)
}

// Content returns a saved content. The error is fs.ErrNotExist when it is
// not kept any more.
func (s *Store) Content(digest string) (content []byte, err error) {
	name, former, err := s.contentNames(digest)
	if err != nil {
		return nil, err
	}
	content, err = s.readContent(name, digest)
	if errors.Is(err, fs.ErrNotExist) && former != "" {
		return s.readContent(former, digest)
	}
	return content, err
}

func (s *Store) readContent(name, digest string) ([]byte, error) {
	text, err := s.files.read(name)
	if err != nil {
		return nil, err
	}
	matches := func(content []byte) bool {
		sum := sha256.Sum256(content)
		return hex.EncodeToString(sum[:]) == digest
	}
	if name == clearContentName(digest) {
		if matches(text) {
			return text, nil
		}
		// The versions that did not encrypt the contents compressed them.
	} else {
		s.mutex.Lock()
		text, err = s.open(name, text)
		s.mutex.Unlock()
		if err != nil {
			return nil, err
		}
	}
	damaged := fmt.Errorf("%s is damaged: its content does not match its name", s.files.path(name))
	reader, err := gzip.NewReader(bytes.NewReader(text))
	if err != nil {
		return nil, damaged
	}
	content, err := io.ReadAll(reader)
	if err != nil || !matches(content) {
		return nil, damaged
	}
	return content, nil
}

// Prune deletes the contents that no version of the state names. The store
// must be locked.
func (s *Store) Prune(state *State) error {
	if err := s.Convert(); err != nil {
		return err
	}
	return s.prune(state)
}

func (s *Store) prune(state *State) error {
	kept := map[string]bool{}
	for _, resource := range state.Resources {
		for _, version := range resource.Versions {
			name, _, err := s.contentNames(version.SHA256)
			if err != nil {
				return err
			}
			kept[name] = true
		}
	}
	names, err := s.files.list(contentsName)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !kept[name] {
			if err := s.files.remove(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// contentNames returns the name of the file of a content in the form of the store,
// and the one in the other form, empty when it cannot have one.
func (s *Store) contentNames(digest string) (name, former string, err error) {
	if s.inClear {
		s.mutex.Lock()
		defer s.mutex.Unlock()
		if s.salt != nil {
			former = sealedContentName(s.salt, digest)
		}
		return clearContentName(digest), former, nil
	}
	salt, err := s.contentSalt()
	return sealedContentName(salt, digest), clearContentName(digest), err
}

// clearContentName is the name of a content in clear, which tells nothing that the
// file does not.
func clearContentName(digest string) string { return contentsName + "/" + digest }

// sealedContentName is the name of an encrypted content. It depends on a secret of
// the state: a digest in clear would let anyone check a guess.
func sealedContentName(salt []byte, digest string) string {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte(digest))
	return contentsName + "/" + hex.EncodeToString(mac.Sum(nil))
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
