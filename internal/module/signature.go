// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"golang.org/x/crypto/ssh"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Trust tells whose signature is accepted for some repositories.
type Trust struct {
	// Name is the one of a repository, or the start of those of several ones, such
	// as github.com/org.
	Name string
	// Files are the paths of the keys.
	Files []string
	// From tells where it is declared.
	From string
}

func (t Trust) covers(repository string) bool {
	return repository == t.Name || strings.HasPrefix(repository, t.Name+"/")
}

// keyring holds the keys that are trusted for a repository.
type keyring struct {
	pgp []string
	ssh []ssh.PublicKey
	// fingerprints are those of all the keys, and from is where they are
	// declared.
	fingerprints []string
	from         string
}

// keysFor reads the keys of a repository. Those of the longest name count, not the
// ones of the names that hold it. It is nil when no name does.
func keysFor(repository string, trusted []Trust) (*keyring, error) {
	name := ""
	for _, one := range trusted {
		if one.covers(repository) && len(one.Name) > len(name) {
			name = one.Name
		}
	}
	if name == "" {
		return nil, nil
	}
	keys := &keyring{}
	var places []string
	for _, one := range trusted {
		if one.Name != name {
			continue
		}
		places = append(places, one.From)
		for _, path := range one.Files {
			if err := keys.read(path); err != nil {
				return nil, fmt.Errorf("the key %s: %w", path, err)
			}
		}
	}
	keys.from = name + ", at " + strings.Join(places, " and ")
	return keys, nil
}

const pgpKeyBlock = "-----BEGIN PGP PUBLIC KEY BLOCK-----"

// read adds the keys of a file, in the text form of OpenPGP or as those of SSH,
// one on each line.
func (k *keyring) read(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		var detail *os.PathError
		if errors.As(err, &detail) {
			err = detail.Err
		}
		return err
	}
	text := string(content)
	if strings.Contains(text, "PRIVATE KEY") {
		return errors.New("this is a private key. Only the public one goes here, and this one is no longer a secret if somebody else could read it")
	}
	if blocks := strings.Count(text, pgpKeyBlock); blocks > 0 {
		entities, err := openpgp.ReadArmoredKeyRing(strings.NewReader(text))
		if err != nil {
			return fmt.Errorf("this is not an OpenPGP key: %w", err)
		}
		if len(entities) == 0 {
			// GitHub gives such a file for somebody who has no key there.
			return errors.New("the file has no key")
		}
		if blocks > 1 {
			return errors.New("only the first key of this file would be read: put each one in its file")
		}
		k.pgp = append(k.pgp, text)
		for _, entity := range entities {
			k.fingerprints = append(k.fingerprints, fmt.Sprintf("%X", entity.PrimaryKey.Fingerprint))
		}
		return nil
	}
	before := len(k.ssh)
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, options, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err == nil && len(options) > 0 {
			err = errors.New("something comes before the key")
		}
		if err == nil {
			err = checkSSHKey(key)
		}
		if err != nil {
			return fmt.Errorf("it needs an OpenPGP key, as gpg --armor --export writes it, or SSH keys, each one on a line as in a .pub file: %w", err)
		}
		k.ssh = append(k.ssh, key)
		k.fingerprints = append(k.fingerprints, ssh.FingerprintSHA256(key))
	}
	if len(k.ssh) == before {
		return errors.New("the file has no key")
	}
	return nil
}

// checkSSHKey refuses the certificates and the kinds of keys that are too weak.
func checkSSHKey(key ssh.PublicKey) error {
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256:
		return nil
	case ssh.KeyAlgoRSA:
		if holder, ok := key.(ssh.CryptoPublicKey); ok {
			if public, ok := holder.CryptoPublicKey().(*rsa.PublicKey); ok && public.N.BitLen() >= 2048 {
				return nil
			}
		}
		return errors.New("an RSA key has at least 2048 bits")
	}
	return fmt.Errorf("the keys of the kind %s are not accepted", key.Type())
}

// verify returns which key made a signature.
func (k *keyring) verify(payload, signature []byte) (registry.Signer, error) {
	switch {
	case bytes.HasPrefix(signature, []byte(armorPGP)):
		content, err := unarmor(signature)
		if err != nil {
			return registry.Signer{}, fmt.Errorf("the signature cannot be read: %w", err)
		}
		return registry.CheckSignature(k.pgp, payload, content)
	case bytes.HasPrefix(signature, []byte(armorSSH)):
		key, err := verifySSH(payload, signature)
		if err != nil {
			return registry.Signer{}, fmt.Errorf("the signature is wrong: %w", err)
		}
		if !slices.ContainsFunc(k.ssh, func(one ssh.PublicKey) bool { return bytes.Equal(one.Marshal(), key.Marshal()) }) {
			return registry.Signer{}, registry.ErrUnknownKey
		}
		return registry.Signer{Fingerprint: ssh.FingerprintSHA256(key)}, nil
	}
	return registry.Signer{}, errors.New("only the signatures of OpenPGP and of SSH can be checked")
}

func unarmor(signature []byte) ([]byte, error) {
	block, err := armor.Decode(bytes.NewReader(signature))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(block.Body)
}

// sshMagic starts the signatures of SSH and what they sign.
const sshMagic = "SSHSIG"

// sshSignature is what follows it in a signature, as PROTOCOL.sshsig of OpenSSH
// tells.
type sshSignature struct {
	Version                   uint32
	PublicKey                 []byte
	Namespace, Reserved, Hash string
	Signature                 []byte
}

func parseSSH(signature []byte) (*sshSignature, ssh.PublicKey, error) {
	block, _ := pem.Decode(signature)
	if block == nil {
		return nil, nil, errors.New("it is not in the form of SSH")
	}
	content, ok := bytes.CutPrefix(block.Bytes, []byte(sshMagic))
	read := &sshSignature{}
	if !ok || ssh.Unmarshal(content, read) != nil || read.Version != 1 {
		return nil, nil, errors.New("it is not in the form of SSH")
	}
	key, err := ssh.ParsePublicKey(read.PublicKey)
	if err == nil {
		err = checkSSHKey(key)
	}
	return read, key, err
}

// verifySSH returns the key that a signature holds, once it is the one that made
// it. Nothing tells yet whose key it is.
func verifySSH(payload, signature []byte) (ssh.PublicKey, error) {
	read, key, err := parseSSH(signature)
	if err != nil {
		return nil, err
	}
	// The same key may sign other things than what Git holds.
	if read.Namespace != "git" {
		return nil, fmt.Errorf("it is made for %q, not for git", read.Namespace)
	}
	var digest []byte
	switch read.Hash {
	case "sha256":
		sum := sha256.Sum256(payload)
		digest = sum[:]
	case "sha512":
		sum := sha512.Sum512(payload)
		digest = sum[:]
	default:
		return nil, fmt.Errorf("its hash is %q", read.Hash)
	}
	made := &ssh.Signature{}
	if err := ssh.Unmarshal(read.Signature, made); err != nil {
		return nil, err
	}
	if made.Format == ssh.KeyAlgoRSA {
		return nil, errors.New("it uses SHA-1")
	}
	if strings.HasPrefix(key.Type(), "sk-") && (len(made.Rest) == 0 || made.Rest[0]&1 == 0) {
		return nil, errors.New("nobody touched the security key")
	}
	signed := append([]byte(sshMagic), ssh.Marshal(struct {
		Namespace, Reserved, Hash string
		Digest                    []byte
	}{read.Namespace, read.Reserved, read.Hash, digest})...)
	return key, key.Verify(signed, made)
}

// claimed returns the key that a signature says it is from.
func claimed(signature []byte) string {
	switch {
	case bytes.HasPrefix(signature, []byte(armorPGP)):
		if content, err := unarmor(signature); err == nil {
			return issuer(content)
		}
	case bytes.HasPrefix(signature, []byte(armorSSH)):
		if _, key, err := parseSSH(signature); err == nil {
			return "the SSH key " + ssh.FingerprintSHA256(key)
		}
	case bytes.HasPrefix(signature, []byte(armorX509)):
		return "a certificate, which tofa cannot check"
	}
	return unreadable
}

const unreadable = "a key that tofa cannot read"

// issuer returns the key that an OpenPGP signature, in its binary form, says it is from.
func issuer(signature []byte) string {
	read, err := packet.Read(bytes.NewReader(signature))
	if err != nil {
		return unreadable
	}
	if made, ok := read.(*packet.Signature); ok && len(made.IssuerFingerprint) > 0 {
		return fmt.Sprintf("the OpenPGP key, or subkey, %X", made.IssuerFingerprint)
	} else if ok && made.IssuerKeyId != nil {
		return fmt.Sprintf("the OpenPGP key, or subkey, %016X", *made.IssuerKeyId)
	}
	return unreadable
}

// errUnproven tells that nothing proves who made a module. Unlike a wrong
// signature, it can be accepted.
type errUnproven struct{ text, repository string }

func (e *errUnproven) Error() string {
	return e.text + "\nTo use the module without any proof of who made it, accept it with:\n  tofa init -allow-unsigned=" + e.repository
}

// signer returns who signed a version, one of those that are trusted for its
// repository.
func (p *proof) signer(repository string, trusted []Trust) (registry.Signer, error) {
	if len(p.signature) == 0 {
		return registry.Signer{}, &errUnproven{"nothing proves who made the module: neither its tag nor its commit is signed.", repository}
	}
	keys, err := keysFor(repository, trusted)
	if err != nil {
		return registry.Signer{}, err
	}
	if keys == nil {
		file := "KEY.asc"
		if bytes.HasPrefix(p.signature, []byte(armorSSH)) {
			file = "KEY.pub"
		}
		return registry.Signer{}, &errUnproven{fmt.Sprintf(`no key is trusted for %s.
A signature on %s is from
  %s
Ask its owner whether this is their key. Then keep the public key next to the configuration and declare it there:
  trust "%s" {
    keys = ["./%s"]
  }`, repository, p.what, claimed(p.signature), repository, file), repository}
	}
	signer, err := keys.verify(p.payload, p.signature)
	switch {
	case errors.Is(err, registry.ErrUnknownKey):
		return registry.Signer{}, fmt.Errorf("the signature on %s is from\n  %s\nIt is not one of the keys that are trusted for %s:\n  %s", p.what, claimed(p.signature), keys.from, strings.Join(keys.fingerprints, "\n  "))
	case err != nil:
		return registry.Signer{}, fmt.Errorf("the signature on %s, from %s: %w", p.what, claimed(p.signature), err)
	}
	return signer, nil
}
