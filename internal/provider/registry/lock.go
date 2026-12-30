// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"cmp"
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
// versions of its providers and of its modules. OpenTofu has its own, and removes from it what it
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

// ModuleLock is a version of a repository of modules that a configuration uses.
type ModuleLock struct {
	Repository string `hcl:"repository,label"`
	// Ref is the tag of the version, or a commit when the configuration asks for
	// one.
	Ref string `hcl:"ref,label"`
	// Commit is the one that the tag names.
	Commit string `hcl:"commit"`
	// Constraints are those that chose this version, without any when the
	// configuration gives the ref.
	Constraints []string `hcl:"constraints,optional"`
	// SignedBy is the fingerprint of the key that signed the tag or the commit.
	SignedBy string `hcl:"signed_by,optional"`
	// Unsigned tells that it was accepted without a proof of who made it.
	Unsigned bool `hcl:"unsigned,optional"`
	// Hash is the one of the names and the contents of its files, as the h1: of
	// a provider.
	Hash string `hcl:"hash"`
}

func (l *ModuleLock) compare(other *ModuleLock) int {
	return cmp.Or(strings.Compare(l.Repository, other.Repository), strings.Compare(l.Ref, other.Ref))
}

// Locked is what a lock file holds.
type Locked struct {
	Providers Locks
	Modules   []*ModuleLock
}

// ReadLocks reads the providers of the lock file of a directory. There is no
// lock without it.
func ReadLocks(dir string) (Locks, error) {
	locked, err := ReadLocked(dir)
	return locked.Providers, err
}

// ReadLocked reads the lock file of a directory, which can be missing.
func ReadLocked(dir string) (Locked, error) {
	path := filepath.Join(dir, LockFile)
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Locked{Providers: Locks{}}, nil
	}
	if err != nil {
		return Locked{}, err
	}
	file, diags := hclparse.NewParser().ParseHCL(text, path)
	if diags.HasErrors() {
		return Locked{}, diags
	}
	var content struct {
		Providers []*Lock       `hcl:"provider,block"`
		Modules   []*ModuleLock `hcl:"module,block"`
	}
	if diags := gohcl.DecodeBody(file.Body, nil, &content); diags.HasErrors() {
		return Locked{}, diags
	}
	locks := Locks{}
	for _, lock := range content.Providers {
		address, err := ParseAddress(lock.Address)
		if err == nil && address.String() != lock.Address {
			err = fmt.Errorf("%q is not a whole address: it is %q", lock.Address, address)
		}
		if err == nil && address.Type == "" {
			err = fmt.Errorf("%q does not tell the name of the provider", lock.Address)
		}
		if err == nil {
			_, err = parseVersion(lock.Version)
		}
		if err == nil && locks[lock.Address] != nil {
			err = fmt.Errorf("%s is there twice", lock.Address)
		}
		if err != nil {
			return Locked{}, fmt.Errorf("%s: %w", path, err)
		}
		locks[lock.Address] = lock
	}
	slices.SortFunc(content.Modules, (*ModuleLock).compare)
	for i, lock := range content.Modules {
		if i > 0 && lock.compare(content.Modules[i-1]) == 0 {
			return Locked{}, fmt.Errorf("%s: %s %s is there twice", path, lock.Repository, lock.Ref)
		}
	}
	return Locked{Providers: locks, Modules: content.Modules}, nil
}

// Update changes the locks of a directory. The file only changes when all went
// well, and no other command changes it at the same time.
func Update(ctx context.Context, dir string, change func(locked *Locked) error) error {
	unlock, err := LockDir(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	locked, err := ReadLocked(dir)
	if err == nil {
		err = change(&locked)
	}
	if err != nil {
		return err
	}
	return locked.Write(dir)
}

// Write writes a lock file that only has providers.
func (l Locks) Write(dir string) error { return Locked{Providers: l}.Write(dir) }

// Write writes the lock file of a directory, unless it already is as it must
// be.
func (l Locked) Write(dir string) error {
	path := filepath.Join(dir, LockFile)
	text := l.text()
	current, err := os.ReadFile(path)
	if err == nil && string(current) == string(text) || errors.Is(err, fs.ErrNotExist) && len(l.Providers)+len(l.Modules) == 0 {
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

// String returns the lock file.
func (l Locked) String() string { return string(l.text()) }

func (l Locked) text() []byte {
	file := hclwrite.NewEmptyFile()
	body := file.Body()
	of := "the providers"
	if len(l.Modules) > 0 {
		of = "the providers and of the modules"
	}
	body.AppendUnstructuredTokens(comment("# Written by \"tofa init\": the versions of " + of + " and their hashes.\n# Commit this file.\n"))
	for _, lock := range slices.SortedFunc(slices.Values(l.Modules), (*ModuleLock).compare) {
		body.AppendNewline()
		block := body.AppendNewBlock("module", []string{lock.Repository, lock.Ref}).Body()
		block.SetAttributeValue("commit", cty.StringVal(lock.Commit))
		if len(lock.Constraints) > 0 {
			var constraints []cty.Value
			for _, text := range slices.Compact(slices.Sorted(slices.Values(lock.Constraints))) {
				constraints = append(constraints, cty.StringVal(text))
			}
			block.SetAttributeValue("constraints", cty.ListVal(constraints))
		}
		writeSigner(block, lock.SignedBy, lock.Unsigned)
		block.SetAttributeValue("hash", cty.StringVal(lock.Hash))
	}
	for _, address := range slices.Sorted(maps.Keys(l.Providers)) {
		lock := l.Providers[address]
		body.AppendNewline()
		block := body.AppendNewBlock("provider", []string{address}).Body()
		block.SetAttributeValue("version", cty.StringVal(lock.Version))
		if lock.Constraints != "" {
			block.SetAttributeValue("constraints", cty.StringVal(lock.Constraints))
		}
		writeSigner(block, lock.SignedBy, lock.Unsigned)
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

func writeSigner(block *hclwrite.Body, signedBy string, unsigned bool) {
	if signedBy != "" {
		block.SetAttributeValue("signed_by", cty.StringVal(signedBy))
	}
	if unsigned {
		block.SetAttributeValue("unsigned", cty.True)
	}
}

func comment(text string) hclwrite.Tokens {
	return hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte(text)}}
}
