// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"filippo.io/age"
)

// ErrNoKey reports an encrypted state whose key is missing.
var ErrNoKey = errors.New("the state is encrypted and its key is missing")

// keys holds the identities of a key file, which has the format of
// age-keygen. All of them decrypt, and what is encrypted is for all of them.
type keys struct {
	identities []age.Identity
	recipients []age.Recipient
}

// readKeys reads a key file. The error is fs.ErrNotExist when there is none.
func readKeys(path string) (*keys, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can access the key %s: run chmod 600 on it", path)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	identities, err := age.ParseIdentities(bytes.NewReader(text))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	read := &keys{identities: identities}
	for _, identity := range identities {
		switch identity := identity.(type) {
		case *age.HybridIdentity:
			read.recipients = append(read.recipients, identity.Recipient())
		case *age.X25519Identity:
			read.recipients = append(read.recipients, identity.Recipient())
		default:
			return nil, fmt.Errorf("%s: this type of key is not supported", path)
		}
	}
	return read, nil
}

// createKey writes a new key file. It never replaces one.
func createKey(path string) (err error) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := fmt.Fprintf(file, "# Key of the states of tofa\n# public key: %s\n%s\n", identity.Recipient(), identity); err != nil {
		return err
	}
	return file.Sync()
}

// creating keeps two states of this command from both creating the key.
var creating sync.Mutex

// readOrCreateKeys returns the keys, and creates one when there is none.
func (s *Store) readOrCreateKeys() (*keys, error) {
	creating.Lock()
	defer creating.Unlock()
	read, err := readKeys(s.keyFile)
	if !errors.Is(err, fs.ErrNotExist) {
		return read, err
	}
	if err := createKey(s.keyFile); err != nil {
		return nil, err
	}
	s.KeyCreated = true
	return readKeys(s.keyFile)
}

func (s *Store) encrypt(text []byte) ([]byte, error) {
	if s.keys == nil {
		read, err := s.readOrCreateKeys()
		if err != nil {
			return nil, err
		}
		s.keys = read
	}
	var encrypted bytes.Buffer
	writer, err := age.Encrypt(&encrypted, s.keys.recipients...)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(text); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return encrypted.Bytes(), nil
}

// decrypt reads a file of the state.
func (s *Store) decrypt(name string) ([]byte, error) {
	text, err := s.files.read(name)
	if err != nil {
		return nil, err
	}
	return s.open(name, text)
}

// open decrypts the content of a file.
func (s *Store) open(name string, text []byte) ([]byte, error) {
	if s.keys == nil {
		read, err := readKeys(s.keyFile)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNoKey, s.keyFile)
		}
		if err != nil {
			return nil, err
		}
		s.keys = read
	}
	reader, err := age.Decrypt(bytes.NewReader(text), s.keys.identities...)
	var otherKey *age.NoIdentityMatchError
	if errors.As(err, &otherKey) {
		return nil, fmt.Errorf("%s was encrypted with another key than those of %s: set TOFA_KEY_FILE to the file of its key, or add its key to your file", s.files.path(name), s.keyFile)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), err)
	}
	decrypted, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), err)
	}
	return decrypted, nil
}
