// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// protocols are the versions of the protocol of the providers that tofa speaks.
var protocols = []string{"5", "6"}

// archiveHash is the start of the hash of an archive in the lock file.
const archiveHash = "zh:"

// Requirement is a provider that a configuration asks for.
type Requirement struct {
	Address    Address
	Constraint Constraint
	// From tells where it is declared.
	From string
	// OnMachine tells that the provider runs on a machine too.
	OnMachine bool
}

// Installer installs the providers of a configuration.
type Installer struct {
	// Cache is the directory of the providers.
	Cache    string
	Platform Platform
	// Machines are the platforms of the machines, for the providers that run on them.
	Machines []Platform
	// Upgrade tells to choose the newest versions again.
	Upgrade bool
	// Unsigned holds the providers accepted without a signature.
	Unsigned []Address
	// Publishers tells whom to trust for the releases of GitHub. When it is nil, only
	// the versions that are locked with their hashes are installed: they were checked.
	Publishers Publishers
	// Transport reaches the registries, the usual one when it is nil.
	Transport http.RoundTripper
	// Tokens are those of the registries that need one.
	Tokens Tokens
	// Say tells what is done, on one line.
	Say func(text string)

	client *Client
}

// Install puts the providers in the cache, each one checked. It returns their
// versions, given those that were locked before.
func (i *Installer) Install(ctx context.Context, requirements []Requirement, before Locks) (Locks, error) {
	i.client = NewClient(i.Transport, i.Tokens)
	needed := map[Address][]Requirement{}
	for _, one := range requirements {
		needed[one.Address] = append(needed[one.Address], one)
	}
	for _, address := range i.Unsigned {
		if len(needed[address]) == 0 {
			return nil, fmt.Errorf("the configuration does not use %s, which -allow-unsigned names", address.Short())
		}
	}
	after := Locks{}
	order := slices.SortedFunc(maps.Keys(needed), func(a, b Address) int { return strings.Compare(a.String(), b.String()) })
	for _, address := range order {
		lock, err := i.install(ctx, address, needed[address], before[address.String()])
		if err == nil && slices.ContainsFunc(needed[address], func(one Requirement) bool { return one.OnMachine }) {
			lock, err = i.installForMachines(ctx, address, needed[address], lock)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", address.Short(), err)
		}
		after[address.String()] = lock
	}
	return after, nil
}

// installForMachines installs the version that was chosen for the platforms of the
// machines, and returns its lock with their hashes.
func (i *Installer) installForMachines(ctx context.Context, address Address, needed []Requirement, lock *Lock) (_ *Lock, err error) {
	other := *i
	other.Upgrade = false
	for _, other.Platform = range i.Machines {
		if other.Platform == i.Platform {
			continue
		}
		if lock, err = other.install(ctx, address, needed, lock); err != nil {
			return nil, err
		}
	}
	return lock, nil
}

// install returns the new lock of a provider, once it is in the cache.
func (i *Installer) install(ctx context.Context, address Address, needed []Requirement, former *Lock) (*Lock, error) {
	lock, err := i.choose(ctx, address, needed, former)
	if err != nil {
		return nil, err
	}
	name := address.Short() + " " + lock.Version
	if i.Platform != ThisPlatform {
		name += " for " + i.Platform.String()
	}

	parent := versionDir(i.Cache, address, lock.Version)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	unlock, err := LockDir(ctx, parent)
	if err != nil {
		return nil, err
	}
	defer unlock()
	installed := filepath.Join(parent, i.Platform.String())
	present, _ := HashPackage(installed)
	if err := i.stillTrusted(address, lock); err != nil {
		return nil, fmt.Errorf("version %s: %w", lock.Version, err)
	}
	if present != "" && lock.Has(present) && i.proven(address, lock) {
		i.Say(name + ": already installed")
		return lock, nil
	}

	temporary, remove, err := Temporary(parent)
	if err != nil {
		return nil, err
	}
	defer remove()

	i.Say(name + ": downloading")
	unpacked, trust, err := i.download(ctx, address, lock, temporary)
	if err != nil {
		return nil, fmt.Errorf("version %s: %w", lock.Version, err)
	}
	hash, err := HashPackage(unpacked)
	if err != nil {
		return nil, err
	}
	if hash != present {
		if err := Swap(temporary, unpacked, installed); err != nil {
			return nil, err
		}
	}
	if !lock.Has(hash) {
		lock.Hashes = append(lock.Hashes, hash)
	}
	i.Say(name + ": installed, " + trust)
	if former != nil && former.SignedBy != "" && lock.SignedBy != "" && former.SignedBy != lock.SignedBy {
		i.Say(name + ": warning, " + former.Version + " was signed by another key, " + former.SignedBy)
	}
	return lock, nil
}

// choose returns the lock of the version to install, without hashes when it is
// another version than before.
func (i *Installer) choose(ctx context.Context, address Address, needed []Requirement, former *Lock) (*Lock, error) {
	var constraints []Constraint
	var texts, places []string
	for _, one := range needed {
		constraints = append(constraints, one.Constraint)
		if text := one.Constraint.String(); text != "" {
			texts = append(texts, text)
			places = append(places, fmt.Sprintf("\n  %s asks for %s", one.From, text))
		}
	}
	slices.Sort(texts)
	joined := strings.Join(slices.Compact(texts), ", ")
	if former != nil && !i.Upgrade {
		for _, constraint := range constraints {
			if !constraint.Allows(former.Version) {
				return nil, fmt.Errorf("the version %s of %s does not fit: tofa init -upgrade chooses another one%s", former.Version, LockFile, strings.Join(places, ""))
			}
		}
		kept := *former
		kept.Constraints = joined
		return &kept, nil
	}

	versions, err := i.client.Versions(ctx, address)
	if err != nil {
		return nil, err
	}
	var all, spoken []string
	byName := map[string]Version{}
	for _, one := range versions {
		all = append(all, one.Version)
		byName[one.Version] = one
		if speaks(one.Protocols) {
			spoken = append(spoken, one.Version)
		}
	}
	version := Newest(all, constraints)
	if version == "" {
		detail := strings.Join(places, "")
		if newest := Newest(all, nil); newest != "" {
			detail += "\n  the newest version is " + newest
		}
		return nil, errors.New("no version fits" + detail)
	}
	chosen := byName[version]
	if !speaks(chosen.Protocols) {
		err := unspoken(version, chosen.Protocols)
		if other := Newest(spoken, constraints); other != "" {
			err = fmt.Errorf("%w. The newest one that does is %s: ask for it with version = %q", err, other, other)
		}
		return nil, err
	}
	if len(chosen.Platforms) > 0 && !slices.Contains(chosen.Platforms, i.Platform) {
		var names []string
		for _, one := range chosen.Platforms {
			names = append(names, one.String())
		}
		return nil, fmt.Errorf("the version %s is not made for %s, only for %q", version, i.Platform, strings.Join(names, ", "))
	}
	if former != nil && former.Version == version {
		kept := *former
		kept.Constraints = joined
		return &kept, nil
	}
	return &Lock{Address: address.String(), Version: version, Constraints: joined}, nil
}

// speaks tells whether a provider speaks a protocol of tofa. A registry may
// not tell which ones it speaks: it is seen when the provider starts.
func speaks(spoken []string) bool {
	return len(spoken) == 0 || slices.ContainsFunc(spoken, func(one string) bool {
		major, _, _ := strings.Cut(one, ".")
		return slices.Contains(protocols, major)
	})
}

func unspoken(version string, spoken []string) error {
	return fmt.Errorf("the version %s speaks the version %q of the protocol of the providers, and tofa only the versions %s", version, strings.Join(spoken, ", "), strings.Join(protocols, " and "))
}

// download gets a version, checks it and unpacks it in a directory. It
// completes the lock and tells why the provider is trusted.
func (i *Installer) download(ctx context.Context, address Address, lock *Lock, dir string) (unpacked, trust string, err error) {
	release, err := i.client.Release(ctx, address, lock.Version, i.Platform)
	if err != nil {
		return "", "", err
	}
	if !speaks(release.Protocols) {
		return "", "", unspoken(lock.Version, release.Protocols)
	}
	// The name is signed: with it, another version cannot be given instead.
	start := address.program() + "_" + lock.Version + "_"
	filename := start + i.Platform.String() + ".zip"
	if release.Filename != filename {
		return "", "", fmt.Errorf("the registry gives the file %q instead of %s", release.Filename, filename)
	}
	text, err := i.client.File(ctx, release, release.SumsURL)
	if err != nil && errors.Is(err, errNotFound) && address.Repository != "" {
		return "", "", fmt.Errorf("%s has no release %s with %s", address.Origin(), lock.Version, release.SumsURL)
	}
	if err != nil {
		return "", "", err
	}
	if address.Repository != "" {
		trust, err = i.authenticateRelease(ctx, address, release, lock, text)
	} else {
		trust, err = i.authenticate(ctx, address, release, lock, text)
	}
	if err != nil {
		return "", "", err
	}
	sums := readSums(text)
	sum, ok := sums[filename]
	if !ok {
		return "", "", fmt.Errorf("the sums of the publisher have no %s", filename)
	}
	if len(lock.Hashes) > 0 && !lock.Has(archiveHash+sum) {
		return "", "", fmt.Errorf("%s has not the sum of %s: the version was changed since, or this platform was added. To accept it, remove the provider from %s", filename, LockFile, LockFile)
	}

	path := filepath.Join(dir, "archive.zip")
	if err := i.archive(ctx, release, path, sum); err != nil {
		return "", "", err
	}
	unpacked = filepath.Join(dir, "package")
	if err := Unpack(path, unpacked, address.program()); err != nil {
		return "", "", err
	}
	if len(lock.Hashes) == 0 {
		// Those of the other platforms are for the other computers.
		for name, sum := range sums {
			if strings.HasPrefix(name, start) && strings.HasSuffix(name, ".zip") {
				lock.Hashes = append(lock.Hashes, archiveHash+sum)
			}
		}
	}
	return unpacked, trust, nil
}

// authenticate checks who made the sums. Without a key, somebody must have
// accepted it: the option, or the lock file for this version.
func (i *Installer) authenticate(ctx context.Context, address Address, release *Release, lock *Lock, sums []byte) (string, error) {
	keys := release.Keys()
	if len(keys) == 0 {
		switch {
		case lock.SignedBy != "":
			return "", fmt.Errorf("the registry has no key for it any more, and %s says that it was signed by %s", LockFile, lock.SignedBy)
		case !lock.Unsigned && !slices.Contains(i.Unsigned, address):
			return "", fmt.Errorf("the registry has no key of its publisher: nothing proves who made it. To accept what the registry gives, use tofa init -allow-unsigned=%s", address.Short())
		}
		lock.Unsigned = true
		return "NOT SIGNED: only the registry vouches for it", nil
	}
	if release.SignatureURL == "" {
		return "", errors.New("the sums are not signed, and the registry has a key of the publisher")
	}
	signature, err := i.client.File(ctx, release, release.SignatureURL)
	if err != nil {
		return "", fmt.Errorf("the signature of the sums: %w", err)
	}
	signer, err := CheckSignature(keys, sums, signature)
	if err != nil {
		return "", err
	}
	lock.SignedBy, lock.Unsigned = signer.Fingerprint, false
	return "signed by " + signer.String(), nil
}

// readSums reads the SHA-256 sums of files by name, as sha256sum writes them.
func readSums(text []byte) map[string]string {
	sums := map[string]string{}
	for line := range strings.Lines(string(text)) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if sum, err := hex.DecodeString(fields[0]); err == nil && len(sum) == sha256.Size {
			sums[strings.TrimPrefix(fields[1], "*")] = hex.EncodeToString(sum)
		}
	}
	return sums
}

// archive downloads the archive of a release and checks its sum.
func (i *Installer) archive(ctx context.Context, release *Release, path, want string) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	sum := sha256.New()
	if err := i.client.Archive(ctx, release, io.MultiWriter(file, sum)); err != nil {
		return err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		return fmt.Errorf("the archive was altered: its sum is %s instead of %s", got, want)
	}
	return nil
}
