// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Publishers checks the files of the releases of a repository with the keys that are
// trusted for it, the same ones as for its modules.
type Publishers []Trust

// Check returns which key made the detached OpenPGP signature of a file, in its binary or in its
// text form.
func (p Publishers) Check(repository string, file, signature []byte) (registry.Signer, error) {
	keys, err := keysFor(repository, p)
	if err != nil {
		return registry.Signer{}, err
	}
	if len(signature) == 0 {
		return registry.Signer{}, fmt.Errorf("the sums of the release are not signed: %w", registry.ErrUnproven)
	}
	if bytes.HasPrefix(signature, []byte(armorPGP)) {
		if signature, err = unarmor(signature); err != nil {
			return registry.Signer{}, fmt.Errorf("the signature of the sums cannot be read: %w", err)
		}
	}
	from := issuer(signature)
	if keys == nil {
		return registry.Signer{}, fmt.Errorf(`no key is trusted for %s: %w.
The signature of the sums is from
  %s
Ask its owner whether this is their key. Then keep the public key next to the configuration and declare it there:
  trust "%s" {
    keys = ["./KEY.asc"]
  }`, repository, registry.ErrUnproven, from, repository)
	}
	signer, err := registry.CheckSignature(keys.pgp, file, signature)
	switch {
	case errors.Is(err, registry.ErrUnknownKey):
		return registry.Signer{}, fmt.Errorf("the signature of the sums is from\n  %s\nIt is not one of the OpenPGP keys that are trusted for %s:\n  %s", from, keys.from, strings.Join(keys.fingerprints, "\n  "))
	case err != nil:
		return registry.Signer{}, fmt.Errorf("the signature of the sums, from %s: %w", from, err)
	}
	return signer, nil
}

// Trusts tells whether an OpenPGP key is trusted for a repository, and is not revoked.
func (p Publishers) Trusts(repository, fingerprint string) (bool, error) {
	keys, err := keysFor(repository, p)
	if err != nil || keys == nil {
		return false, err
	}
	return slices.ContainsFunc(keys.pgp, func(text string) bool {
		entities, err := openpgp.ReadArmoredKeyRing(strings.NewReader(text))
		return err == nil && slices.ContainsFunc(entities, func(one *openpgp.Entity) bool {
			return fmt.Sprintf("%X", one.PrimaryKey.Fingerprint) == fingerprint && !one.Revoked(time.Now())
		})
	}), nil
}
