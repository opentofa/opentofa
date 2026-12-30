// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ErrInClear reports a state in clear where an encrypted one is expected.
var ErrInClear = errors.New("this state is not encrypted, and the configuration expects it to be: whoever writes in the bucket may have put it there. If it is yours, set encrypted = false in the state block that names it, or encrypt it with tofa init -migrate-state in its configuration")

var errDamaged = errors.New("this is not what tofa writes")

// sealedPrefix starts what age encrypts.
const sealedPrefix = "age-encryption.org/"

func isSealed(text []byte) bool { return bytes.HasPrefix(text, []byte(sealedPrefix)) }

// stateName returns the name of the state in one of its two forms.
func stateName(inClear bool) string {
	if inClear {
		return clearName
	}
	return fileName
}

func isState(name string) bool { return name == fileName || name == clearName }

// InClear has the store write everything in clear. What is encrypted is still
// read. It is called before any other method.
func (s *Store) InClear() { s.inClear = true }

// IsInClear tells whether the store writes everything in clear.
func (s *Store) IsInClear() bool { return s.inClear }

// Converts tells whether the state that was read is in another form than the one
// that the store writes.
func (s *Store) Converts() bool { return s.former != nil }

// Notice tells how the next write changes the form of the state that was read, empty
// when it does not.
func (s *Store) Notice() string {
	switch {
	case !s.Converts():
		return ""
	case s.inClear:
		return "The state is encrypted and will be written in clear, as the configuration asks: whoever can read it will read its secrets.\n"
	}
	return "The state is in clear and will be encrypted.\n"
}

// Convert gives the state that was read, and its contents, the form that the store
// writes. The former ones are only deleted once the new ones are there, and nothing
// else changes until then: whichever is left by an interruption is right. The
// store must be locked. Write and Prune do it, but it is better done before what
// they save.
func (s *Store) Convert() (err error) {
	if s.converted {
		return nil
	}
	if b, ok := s.files.(*bucketFiles); ok && !b.direct {
		// The former state is still there after a failure: nothing has to wait here.
		b.direct = true
		defer func() { b.direct = false }()
	}
	var former *State
	if s.former != nil {
		if former, err = s.decode(stateName(!s.inClear), s.former); err != nil {
			return err
		}
		err = s.eachContent(former, func(_ string, content []byte) error {
			_, err := s.PutContent(content)
			return err
		})
		if err != nil {
			return err
		}
		if err := s.write(former); err != nil {
			return err
		}
	}
	other := stateName(!s.inClear)
	left, err := s.files.exists(other)
	if err != nil {
		return err
	}
	if former != nil || left && s.trusted {
		if err := s.convertHistory(); err != nil {
			return err
		}
	}
	if left {
		if err := s.files.remove(other); err != nil {
			return err
		}
	}
	s.former, s.converted = nil, true
	if err := s.keepForm(); err != nil || former == nil {
		return err
	}
	return s.prune(former)
}

// Readable returns a value as JSON for a person.
func Readable(value any) ([]byte, error) {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(value)
	return text.Bytes(), err
}

// openAny returns the text of a file that is encrypted or not. One in clear proves
// nothing about who wrote it, and only holds what can be shown.
func (s *Store) openAny(name string, text []byte) ([]byte, error) {
	if isSealed(text) {
		return s.open(name, text)
	}
	if !isPrintable(string(text)) {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), errDamaged)
	}
	return text, nil
}

func isPrintable(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}
