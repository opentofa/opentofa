// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Installer installs the modules of a configuration as they are asked for: a
// module tells which other ones it needs. It is not for several goroutines at
// once.
type Installer struct {
	// Context ends the downloads.
	Context context.Context
	// Former holds the versions that were locked before.
	Former []*registry.ModuleLock
	// Upgrade tells to choose the newest versions again.
	Upgrade bool
	// Unsigned holds the names of the repositories accepted without a proof of
	// who made them.
	Unsigned []string
	// Say tells what is done, on one line.
	Say func(text string)

	limit  limits
	locks  []*registry.ModuleLock
	opened map[*registry.ModuleLock]*Tree
	refs   map[string]map[string]string
}

// NewInstaller returns an installer whose versions are chosen again only when
// they are not locked.
func NewInstaller(ctx context.Context, former []*registry.ModuleLock, say func(string)) *Installer {
	return &Installer{Context: ctx, Former: former, Say: say, limit: usual, opened: map[*registry.ModuleLock]*Tree{}, refs: map[string]map[string]string{}}
}

// Locks returns the versions of the modules that were asked for.
func (i *Installer) Locks() []*registry.ModuleLock { return i.locks }

// Uses tells whether a module of a repository was asked for.
func (i *Installer) Uses(repository string) bool {
	return slices.ContainsFunc(i.locks, func(lock *registry.ModuleLock) bool { return lock.Repository == repository })
}

// Open returns the files of a version, once they are in the cache and checked.
func (i *Installer) Open(source *Source, trusted []Trust) (*Tree, error) {
	lock, err := find(i.locks, source)
	if err != nil {
		return nil, err
	}
	if lock != nil {
		return i.opened[lock], nil
	}
	ref, former, err := i.choose(source)
	if err != nil {
		return nil, err
	}
	same := func(one *registry.ModuleLock) bool { return one.Repository == source.Repository && one.Ref == ref }
	if at := slices.IndexFunc(i.locks, same); at >= 0 {
		// Another constraint chose the same version.
		lock = i.locks[at]
	} else {
		lock = &registry.ModuleLock{Repository: source.Repository, Ref: ref}
		if at := slices.IndexFunc(i.Former, same); at >= 0 {
			*lock = *i.Former[at]
			lock.Constraints = nil
			if err := i.stays(source, lock); err != nil {
				return nil, fmt.Errorf("%s: %w", ref, err)
			}
		}
		tree, err := i.install(source, lock, trusted)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
		i.locks = append(i.locks, lock)
		i.opened[lock] = tree
	}
	if source.Ref == "" {
		lock.Constraints = append(lock.Constraints, source.Constraint.String())
	}
	if former != nil && former.SignedBy != "" && lock.SignedBy != "" && former.SignedBy != lock.SignedBy {
		i.Say(nameOf(lock) + ": warning, " + former.Ref + " was signed by another key, " + former.SignedBy)
	}
	return i.opened[lock], nil
}

// stays checks, when newer versions are asked for, that the tag of a locked one still
// names its commit. Otherwise, what is in the cache needs no network.
func (i *Installer) stays(source *Source, lock *registry.ModuleLock) error {
	if !i.Upgrade || commitID.MatchString(lock.Ref) {
		return nil
	}
	refs, err := i.refsOf(source)
	if err != nil {
		return err
	}
	id := refs[tags+lock.Ref]
	if named := refs[tags+lock.Ref+peeled]; named != "" {
		id = named
	}
	if id != "" && id != lock.Commit {
		return moved(id, lock)
	}
	return nil
}

func moved(id string, lock *registry.ModuleLock) error {
	return fmt.Errorf("the tag was moved. It is now the commit\n  %s\nand %s has\n  %s\nA published version does not change: ask its owner why. To accept the new one, remove this module from the file and run tofa init", id, registry.LockFile, lock.Commit)
}

func nameOf(lock *registry.ModuleLock) string { return lock.Repository + " " + lock.Ref }

// choose returns the ref to install, and the lock that the source had before.
func (i *Installer) choose(source *Source) (ref string, former *registry.ModuleLock, err error) {
	former, err = find(i.Former, source)
	if err != nil || source.Ref != "" {
		return source.Ref, former, err
	}
	if !i.Upgrade {
		if former != nil {
			return former.Ref, former, nil
		}
		// A constraint that is new keeps a version that is already there.
		here := map[string]string{}
		for _, lock := range i.Former {
			if lock.Repository == source.Repository {
				here[lock.Ref] = lock.Commit
			}
		}
		if ref, _, err := newest(here, source.Constraint); err != nil || ref != "" {
			return ref, nil, err
		}
	}
	refs, err := i.refsOf(source)
	if err != nil {
		return "", nil, err
	}
	names := map[string]string{}
	for ref, id := range refs {
		if tag, ok := strings.CutPrefix(ref, tags); ok && !strings.HasSuffix(tag, peeled) {
			names[tag] = id
			if named := refs[ref+peeled]; named != "" {
				names[tag] = named
			}
		}
	}
	ref, last, err := newest(names, source.Constraint)
	if err == nil && ref == "" {
		detail := "it has no tag such as v1.2.3"
		if last != "" {
			detail = "the newest version is " + last
		}
		err = fmt.Errorf("no version fits %s: %s", source.Constraint, detail)
	}
	return ref, former, err
}

// newest returns the tag of the newest version that fits, and the newest version
// of all, both empty when there is none.
func newest(names map[string]string, constraint registry.Constraint) (ref, last string, err error) {
	byVersion := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		// Two versions are the same one with other metadata, which come after a +.
		if refPattern.MatchString(name) && !strings.Contains(name, "+") {
			byVersion[versionOf(name)] = append(byVersion[versionOf(name)], name)
		}
	}
	versions := slices.Collect(maps.Keys(byVersion))
	last = registry.Newest(versions, nil)
	version := registry.Newest(versions, []registry.Constraint{constraint})
	if version == "" {
		return "", last, nil
	}
	found := byVersion[version]
	if len(found) > 1 && names[found[0]] != names[found[1]] {
		return "", "", fmt.Errorf("the tags %s are for the same version, and are not the same: name one with ?ref=", strings.Join(found, " and "))
	}
	return found[0], last, nil
}

// errReach tells that a repository cannot be read.
type errReach struct {
	url string
	err error
}

func (e *errReach) Error() string {
	return "cannot read " + e.url + "\n" + e.err.Error() + "\nGit must reach it without asking anything. To see what it needs, run:\n  git ls-remote " + e.url
}

func (e *errReach) Unwrap() error { return e.err }

// refsOf returns the tags and the branches of a repository, asked once.
func (i *Installer) refsOf(source *Source) (refs map[string]string, err error) {
	if refs := i.refs[source.URL]; refs != nil {
		return refs, nil
	}
	dir, err := os.MkdirTemp("", "tofa-git-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	from := &git{dir: dir, limit: i.limit}
	if refs, err = from.refs(i.Context, source.URL); err != nil {
		return nil, &errReach{source.URL, err}
	}
	i.refs[source.URL] = refs
	return refs, nil
}

// install puts a version in the cache, unless it is there, and completes its lock.
func (i *Installer) install(source *Source, lock *registry.ModuleLock, trusted []Trust) (*Tree, error) {
	cache, err := registry.CacheDir(cacheName)
	if err != nil {
		return nil, err
	}
	parent := repositoryDir(cache, lock.Repository)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	unlock, err := registry.LockDir(i.Context, parent)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var untrusted error
	if lock.Hash != "" {
		tree, signer, err := check(cache, lock, trusted)
		if err == nil {
			if signer.Fingerprint != "" {
				lock.SignedBy, lock.Unsigned = signer.Fingerprint, false
			}
			i.Say(nameOf(lock) + ": already installed")
			return tree, nil
		}
		var missing *errNotHere
		if !errors.As(err, &missing) {
			// The owner may have signed the same version again.
			untrusted = err
		}
	}

	temporary, remove, err := registry.Temporary(parent)
	if err != nil {
		return nil, err
	}
	defer remove()
	i.Say(nameOf(lock) + ": downloading")
	made := filepath.Join(temporary, "made")
	trust, err := i.download(source, lock, trusted, temporary, made)
	var unreached *errReach
	switch {
	case i.Context.Err() != nil:
		return nil, context.Cause(i.Context)
	case untrusted != nil && errors.As(err, &unreached):
		return nil, untrusted
	case err != nil:
		return nil, err
	}
	final := versionDir(cache, lock)
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return nil, err
	}
	if err := registry.Swap(temporary, made, final); err != nil {
		return nil, err
	}
	i.Say(nameOf(lock) + ": installed, " + trust)
	return treeOf(cache, lock), nil
}

// locate returns what to fetch for a ref, and the object it names.
func (i *Installer) locate(source *Source, ref string) (from, id string, err error) {
	if commitID.MatchString(ref) {
		return ref, ref, nil
	}
	refs, err := i.refsOf(source)
	if err != nil {
		return "", "", err
	}
	if id := refs[tags+ref]; id != "" {
		return tags + ref, id, nil
	}
	if id := refs[branches+ref]; id != "" {
		return "", "", fmt.Errorf("this is a branch, whose files change: name a tag, or the commit that it has now, %s", id)
	}
	return "", "", errors.New("the repository has no such tag")
}

// download gets a version, checks it and writes it in a new directory. It
// completes the lock, and tells why the version is trusted.
func (i *Installer) download(source *Source, lock *registry.ModuleLock, trusted []Trust, temporary, made string) (trust string, err error) {
	from, id, err := i.locate(source, lock.Ref)
	if err != nil {
		return "", err
	}
	repository := &git{dir: temporary, limit: i.limit}
	if err := repository.fetch(i.Context, source.URL, from, id); err != nil {
		return "", &errReach{source.URL, err}
	}
	// What is there counts, not what git tells about it.
	all, err := repository.open(i.Context)
	if err != nil {
		return "", err
	}
	defer all.close()
	kind, body, err := all.read(id, i.limit.size)
	if err != nil {
		return "", err
	}
	var tagBody []byte
	if kind == kindTag {
		named, err := parseTag(body)
		if err != nil {
			return "", err
		}
		if named.kind != kindCommit {
			return "", fmt.Errorf("the tag names a %s, not a commit", named.kind)
		}
		tagBody, id = body, named.object
		if body, err = all.readAs(kindCommit, id, i.limit.size); err != nil {
			return "", err
		}
	} else if kind != kindCommit {
		return "", fmt.Errorf("it names a %s, not a commit", kind)
	}
	if lock.Commit != "" && id != lock.Commit {
		return "", moved(id, lock)
	}
	found, err := prove(lock.Ref, id, body, tagBody)
	if err != nil {
		return "", err
	}
	if trust, err = i.accept(found, lock, trusted); err != nil {
		return "", err
	}
	if err := os.Mkdir(made, 0o700); err != nil {
		return "", err
	}
	files := filepath.Join(made, filesName)
	if err := writeTree(all, found.tree, files, i.limit); err != nil {
		return "", err
	}
	hash, err := registry.HashPackage(files)
	if err != nil {
		return "", err
	}
	if lock.Hash != "" && hash != lock.Hash {
		return "", fmt.Errorf("the files of the commit are not those of %s: the file was changed. Remove this module from it and run tofa init", registry.LockFile)
	}
	lock.Commit, lock.Hash = id, hash
	if err := os.WriteFile(filepath.Join(made, commitName), body, 0o600); err != nil {
		return "", err
	}
	if tagBody != nil {
		return trust, os.WriteFile(filepath.Join(made, tagName), tagBody, 0o600)
	}
	return trust, nil
}

// accept checks who signed a version. Without a proof, somebody must have accepted
// it: the option, or the lock file for this version.
func (i *Installer) accept(found *proof, lock *registry.ModuleLock, trusted []Trust) (string, error) {
	signer, err := found.signer(lock.Repository, trusted)
	var unproven *errUnproven
	if errors.As(err, &unproven) && (lock.Unsigned || slices.Contains(i.Unsigned, lock.Repository)) {
		lock.SignedBy, lock.Unsigned = "", true
		return "NOT VERIFIED: nothing proves who made it", nil
	}
	if err != nil {
		return "", err
	}
	lock.SignedBy, lock.Unsigned = signer.Fingerprint, false
	trust := found.what + " signed by " + signer.Fingerprint
	if signer.Expired {
		trust += ", a key that has expired since"
	}
	return trust, nil
}
