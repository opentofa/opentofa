// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Publishers tells whose signature is accepted for the releases of a repository of
// GitHub, such as github.com/org/repository. Nobody else vouches for them.
type Publishers interface {
	// Check returns which trusted key made the signature of a file. The error wraps
	// ErrUnproven when no key is declared, or when there is no signature.
	Check(repository string, file, signature []byte) (Signer, error)
	// Trusts tells whether a key is one of those that are trusted now.
	Trusts(repository, fingerprint string) (bool, error)
}

// ErrUnproven tells that nothing proves who made something. Unlike a wrong signature,
// it can be accepted.
var ErrUnproven = errors.New("nothing proves who made it")

// GitHub gives at most this number of releases by page, and these pages are read.
const (
	releasesByPage = 100
	maxPages       = 10
)

const (
	sumsName      = "SHA256SUMS"
	signatureName = sumsName + ".sig"
)

// releases returns the versions that the releases of a repository have. Those without
// the sums of the provider are for something else. No account is used: a private
// repository is as if it did not exist.
func (c *Client) releases(ctx context.Context, address Address) ([]Version, error) {
	var versions []Version
	seen := map[string]bool{}
	for page := 1; page <= maxPages; page++ {
		var list []struct {
			Tag    string `json:"tag_name"`
			Assets []struct {
				Name string `json:"name"`
			} `json:"assets"`
		}
		from := &url.URL{Scheme: "https", Host: "api." + GitHub, Path: "/repos/" + address.Namespace + "/" + address.Repository + "/releases",
			RawQuery: url.Values{"per_page": {strconv.Itoa(releasesByPage)}, "page": {strconv.Itoa(page)}}.Encode()}
		_, err := c.document(ctx, from, &list)
		if errors.Is(err, errNotFound) {
			return nil, errors.New("GitHub has no public repository with this name")
		}
		if err != nil {
			return nil, err
		}
		for _, one := range list {
			version := strings.TrimPrefix(one.Tag, "v")
			if _, err := parseVersion(version); err != nil || seen[version] {
				continue
			}
			for _, program := range address.programs() {
				start := program + "_" + version + "_"
				var platforms []Platform
				hasSums := false
				for _, asset := range one.Assets {
					rest, ok := strings.CutPrefix(asset.Name, start)
					hasSums = hasSums || ok && rest == sumsName
					if name, isArchive := strings.CutSuffix(rest, ".zip"); ok && isArchive {
						if platform, err := ParsePlatform(name); err == nil {
							platforms = append(platforms, platform)
						}
					}
				}
				if hasSums {
					// These sums are the ones that are read, even when another name has some.
					if len(platforms) > 0 {
						seen[version] = true
						versions = append(versions, Version{Version: version, Platforms: platforms})
					}
					break
				}
			}
		}
		if len(list) < releasesByPage {
			break
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("no release has the files of a provider, %s and the archives", sumsOf(address, "VERSION"))
	}
	return versions, nil
}

// releaseOf returns where the files of a version are. The tag of a version is such as
// v1.2.3, or 1.2.3.
func releaseOf(address Address, version string, platform Platform) *Release {
	var all []*Release
	for _, program := range address.programs() {
		start := program + "_" + version + "_"
		archive := start + platform.String() + ".zip"
		for _, tag := range []string{"v" + version, version} {
			base := &url.URL{Scheme: "https", Host: GitHub, Path: "/" + address.Namespace + "/" + address.Repository + "/releases/download/" + tag + "/"}
			all = append(all, &Release{Filename: archive, ArchiveURL: archive, SumsURL: start + sumsName, SignatureURL: start + signatureName, base: base, program: program})
		}
	}
	all[0].others = all[1:]
	return all[0]
}

// sumsOf returns the names that the sums of a version can have.
func sumsOf(address Address, version string) string {
	var names []string
	for _, program := range address.programs() {
		names = append(names, program+"_"+version+"_"+sumsName)
	}
	return strings.Join(names, " or ")
}

// tooMany tells when GitHub answers again somebody who has no account.
func tooMany(reset string) error {
	when := "later"
	if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
		when = "after " + time.Unix(seconds, 0).Local().Format("15:04:05")
	}
	return fmt.Errorf("the server got too many requests from this address: try again %s. A version that %s has is installed without asking for the list of the versions", when, LockFile)
}

// proven tells whether what is locked was accepted by somebody: a signature, or the
// option. It does not count for a registry, which gives the keys.
func (i *Installer) proven(address Address, lock *Lock) bool {
	return address.Repository == "" || i.Publishers == nil || lock.SignedBy != "" || lock.Unsigned
}

// stillTrusted refuses a version whose signer is no longer trusted. This needs no network.
func (i *Installer) stillTrusted(address Address, lock *Lock) error {
	if address.Repository == "" || i.Publishers == nil || lock.SignedBy == "" {
		return nil
	}
	trusted, err := i.Publishers.Trusts(address.Origin(), lock.SignedBy)
	if err == nil && !trusted {
		err = fmt.Errorf("%s says that it was signed by %s, which is not one of the keys that are trusted for %s", LockFile, lock.SignedBy, address.Origin())
	}
	return err
}

// authenticateRelease checks who made the sums of a release of GitHub. Without a proof,
// somebody must have accepted it: the option, or the lock file for this version.
func (i *Installer) authenticateRelease(ctx context.Context, address Address, release *Release, lock *Lock, sums []byte) (string, error) {
	if i.Publishers == nil {
		if len(lock.Hashes) == 0 {
			return "", errors.New("nothing tells whom to trust")
		}
		return "with the hashes that are locked", nil
	}
	signature, err := i.client.File(ctx, release, release.SignatureURL)
	if err != nil && !errors.Is(err, errNotFound) {
		return "", fmt.Errorf("the signature of the sums: %w", err)
	}
	signer, err := i.Publishers.Check(address.Origin(), sums, signature)
	switch {
	case errors.Is(err, ErrUnproven) && lock.SignedBy != "":
		return "", fmt.Errorf("%s says that it was signed by %s, and now %w", LockFile, lock.SignedBy, err)
	case errors.Is(err, ErrUnproven) && (lock.Unsigned || slices.Contains(i.Unsigned, address)):
		lock.Unsigned = true
		return "NOT VERIFIED: nothing proves who made it", nil
	case errors.Is(err, ErrUnproven):
		return "", fmt.Errorf("%w\nTo use the provider without any proof of who made it, accept it with:\n  tofa init -allow-unsigned=%s", err, address.Origin())
	case err != nil:
		return "", err
	}
	lock.SignedBy, lock.Unsigned = signer.Fingerprint, false
	return "signed by " + signer.String(), nil
}
