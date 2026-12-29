// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// LockFile is the name of the file, next to the configuration, that holds the
// versions of its providers. OpenTofu has its own, and removes from it what it
// does not know: this one only has the same form and the same hashes.
const LockFile = ".tofa.lock.hcl"

// Lock is the version of a provider that a configuration uses.
type Lock struct {
	Address string `hcl:"address,label"`
	Version string `hcl:"version"`
	// Constraints are those of the configuration when the version was chosen.
	Constraints string `hcl:"constraints,optional"`
	// SignedBy is the fingerprint of the key that signed the version.
	SignedBy string `hcl:"signed_by,optional"`
	// Unsigned tells that it was accepted without a signature.
	Unsigned bool `hcl:"unsigned,optional"`
	// Hashes are those of OpenTofu: zh: is the SHA-256 of the archive of a
	// platform, h1: the one of the names and the contents of its files.
	Hashes []string `hcl:"hashes"`
}

// Has tells whether a hash is one of those of the version.
func (l *Lock) Has(hash string) bool { return slices.Contains(l.Hashes, hash) }

// Locks holds the locked providers by address.
type Locks map[string]*Lock

// ReadLocks reads the lock file of a directory. There is no lock without it.
func ReadLocks(dir string) (Locks, error) {
	path := filepath.Join(dir, LockFile)
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Locks{}, nil
	}
	if err != nil {
		return nil, err
	}
	file, diags := hclparse.NewParser().ParseHCL(text, path)
	if diags.HasErrors() {
		return nil, diags
	}
	var content struct {
		Providers []*Lock `hcl:"provider,block"`
	}
	if diags := gohcl.DecodeBody(file.Body, nil, &content); diags.HasErrors() {
		return nil, diags
	}
	locks := Locks{}
	for _, lock := range content.Providers {
		address, err := ParseAddress(lock.Address)
		if err == nil && address.String() != lock.Address {
			err = fmt.Errorf("%q is not a whole address: it is %q", lock.Address, address)
		}
		if err == nil {
			_, err = parseVersion(lock.Version)
		}
		if err == nil && locks[lock.Address] != nil {
			err = fmt.Errorf("%s is there twice", lock.Address)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		locks[lock.Address] = lock
	}
	return locks, nil
}

// Update changes the locks of a directory. The file only changes when all went
// well, and no other command changes it at the same time.
func Update(ctx context.Context, dir string, change func(before Locks) (Locks, error)) error {
	unlock, err := LockDir(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	locks, err := ReadLocks(dir)
	if err == nil {
		locks, err = change(locks)
	}
	if err != nil {
		return err
	}
	return locks.Write(dir)
}

// Write writes the lock file of a directory, unless it already is as it must
// be.
func (l Locks) Write(dir string) error {
	path := filepath.Join(dir, LockFile)
	text := l.text()
	current, err := os.ReadFile(path)
	if err == nil && string(current) == string(text) || errors.Is(err, fs.ErrNotExist) && len(l) == 0 {
		return nil
	}
	temporary, err := os.CreateTemp(dir, ".tofa-lock-*")
	if err != nil {
		return err
	}
	_, err = temporary.Write(text)
	// Everybody who reads the configuration reads its lock file.
	err = errors.Join(err, temporary.Chmod(0o644), temporary.Sync(), temporary.Close())
	if err == nil {
		err = os.Rename(temporary.Name(), path)
	}
	if err != nil {
		_ = os.Remove(temporary.Name())
	}
	return err
}

func (l Locks) text() []byte {
	file := hclwrite.NewEmptyFile()
	body := file.Body()
	body.AppendUnstructuredTokens(comment("# Written by \"tofa init\": the versions of the providers and their hashes.\n# Commit this file.\n"))
	for _, address := range slices.Sorted(maps.Keys(l)) {
		lock := l[address]
		body.AppendNewline()
		block := body.AppendNewBlock("provider", []string{address}).Body()
		block.SetAttributeValue("version", cty.StringVal(lock.Version))
		if lock.Constraints != "" {
			block.SetAttributeValue("constraints", cty.StringVal(lock.Constraints))
		}
		if lock.SignedBy != "" {
			block.SetAttributeValue("signed_by", cty.StringVal(lock.SignedBy))
		}
		if lock.Unsigned {
			block.SetAttributeValue("unsigned", cty.True)
		}
		var hashes strings.Builder
		hashes.WriteString("[\n")
		for _, hash := range slices.Compact(slices.Sorted(slices.Values(lock.Hashes))) {
			hashes.Write(hclwrite.TokensForValue(cty.StringVal(hash)).Bytes())
			hashes.WriteString(",\n")
		}
		hashes.WriteString("]")
		block.SetAttributeRaw("hashes", hclwrite.Tokens{{Type: hclsyntax.TokenIdent, Bytes: []byte(hashes.String())}})
	}
	return hclwrite.Format(file.Bytes())
}

func comment(text string) hclwrite.Tokens {
	return hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte(text)}}
}
