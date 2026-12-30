// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// Signer is the key that signed a file.
type Signer struct {
	// Fingerprint is the one of the main key, in hexadecimal.
	Fingerprint string
	// Expired tells that the key has expired since the signature.
	Expired bool
}

// String returns the fingerprint of the key, and tells when it has expired.
func (s Signer) String() string {
	if s.Expired {
		return s.Fingerprint + ", a key that has expired since"
	}
	return s.Fingerprint
}

// ErrUnknownKey tells that a signature is from none of the keys.
var ErrUnknownKey = errors.New("no key that the registry gives made the signature")

// CheckSignature returns which of the keys, in their text form, made the
// detached signature of a file. A key that is revoked, for any reason, signs
// nothing. One that has expired only signs what it signed before.
func CheckSignature(keys []string, file, signature []byte) (Signer, error) {
	var ring openpgp.EntityList
	for _, key := range keys {
		// A key of a kind that is not known cannot be the one that signed.
		if read, err := openpgp.ReadArmoredKeyRing(strings.NewReader(key)); err == nil {
			ring = append(ring, read...)
		}
	}
	made, key, err := verify(ring, file, signature, time.Now())
	expired := errors.Is(err, pgperrors.ErrKeyExpired)
	if expired {
		_, key, err = verify(ring, file, signature, made.CreationTime)
	}
	switch {
	case errors.Is(err, pgperrors.ErrUnknownIssuer):
		return Signer{}, ErrUnknownKey
	case errors.Is(err, pgperrors.ErrKeyRevoked):
		return Signer{}, errors.New("the key that made the signature is revoked")
	case errors.Is(err, pgperrors.ErrKeyExpired):
		return Signer{}, errors.New("the key that made the signature had expired")
	case err != nil:
		return Signer{}, fmt.Errorf("the signature is wrong: %w", err)
	}
	return Signer{Fingerprint: fmt.Sprintf("%X", key.PrimaryKey.Fingerprint), Expired: expired}, nil
}

// verify checks a signature as it would be at a given time.
func verify(ring openpgp.EntityList, file, signature []byte, at time.Time) (*packet.Signature, *openpgp.Entity, error) {
	config := &packet.Config{Time: func() time.Time { return at }}
	return openpgp.VerifyDetachedSignature(ring, bytes.NewReader(file), bytes.NewReader(signature), config)
}
