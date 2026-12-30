// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package moduletest is a server of Git repositories for the tests, on this
// computer, with keys made by the test.
package moduletest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/pem"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"golang.org/x/crypto/ssh"

	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

// Signer signs the tags and the commits.
type Signer interface {
	// Sign returns the signature as Git keeps it.
	Sign(payload []byte) string
	// Public returns the file of the public key.
	Public() string
	Fingerprint() string
}

// PGP is an OpenPGP key, which signs some time after it was made.
type PGP struct {
	*registrytest.Key
	After time.Duration
}

// NewPGP returns an OpenPGP key.
func NewPGP(t *testing.T) *PGP {
	t.Helper()
	return &PGP{registrytest.NewKey(t, time.Hour, 0), time.Second}
}

// Public returns the key in its text form.
func (k *PGP) Public() string { return k.Text() }

// Sign returns a detached signature in its text form.
func (k *PGP) Sign(payload []byte) string {
	var text bytes.Buffer
	writer, err := armor.Encode(&text, "PGP SIGNATURE", nil)
	if err == nil {
		_, err = writer.Write(k.Key.Sign(payload, k.After))
	}
	if err == nil {
		err = writer.Close()
	}
	if err != nil {
		panic(err)
	}
	return text.String() + "\n"
}

// SSH is a key of SSH.
type SSH struct {
	signer ssh.Signer
	// Namespace is what the signatures are for.
	Namespace string
}

// NewSSH returns a key of SSH.
func NewSSH(t *testing.T) *SSH {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return NewSSHFrom(signer)
}

// NewSSHFrom returns a key that signs in its own way.
func NewSSHFrom(signer ssh.Signer) *SSH { return &SSH{signer, "git"} }

// Public returns the line of the key.
func (k *SSH) Public() string { return string(ssh.MarshalAuthorizedKey(k.signer.PublicKey())) }

// Fingerprint returns the one that ssh-keygen shows.
func (k *SSH) Fingerprint() string { return ssh.FingerprintSHA256(k.signer.PublicKey()) }

// Sign returns a signature as ssh-keygen -Y sign makes it.
func (k *SSH) Sign(payload []byte) string {
	digest := sha512.Sum512(payload)
	made, err := k.signer.Sign(rand.Reader, append([]byte("SSHSIG"), ssh.Marshal(struct {
		Namespace, Reserved, Hash string
		Digest                    []byte
	}{k.Namespace, "", "sha512", digest[:]})...))
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "SSH SIGNATURE", Bytes: append([]byte("SSHSIG"), ssh.Marshal(struct {
		Version                   uint32
		Key                       []byte
		Namespace, Reserved, Hash string
		Signature                 []byte
	}{1, k.signer.PublicKey().Marshal(), k.Namespace, "", "sha512", ssh.Marshal(made)})...)}))
}
