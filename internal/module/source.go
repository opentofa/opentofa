// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package module installs the modules that Git repositories have, once their
// signature is checked, and finds them again.
package module

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/opentofa/opentofa/internal/provider/registry"
)

const github = "github.com"

// Source is where a remote module comes from.
type Source struct {
	// Repository is the name of the repository, its host and its path, such as
	// github.com/org/modules. It is the same one over https and ssh.
	Repository string
	// URL is where the repository is.
	URL string
	// Dir is the directory of the module, empty for the one of the repository.
	Dir string
	// Ref is a tag or a whole commit, empty when the version is chosen by the
	// Constraint.
	Ref        string
	Constraint registry.Constraint
}

// Key identifies what a source asks for: two sources with the same one have the
// same files.
func (s *Source) Key() string {
	if s.Ref != "" {
		return s.Repository + "?ref=" + s.Ref
	}
	return s.Repository + " " + s.Constraint.String()
}

// The names of a repository are also names of directories. No part of an address
// starts with a dash: Git would read an option.
var (
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	namePattern = regexp.MustCompile(`^[A-Za-z0-9_~][A-Za-z0-9._~+-]*$`)
	userPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	dirPattern  = regexp.MustCompile(`^[A-Za-z0-9._~+-]+$`)
	refPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]*(/[A-Za-z0-9_][A-Za-z0-9._+-]*)*$`)
)

// The errors about an address never have it: it may hold a password.
var (
	errForm = errors.New(`the source of a module is the path of a directory, which starts with ./ or ../ and from the one of this file, or a Git repository, such as "github.com/ORG/REPO//DIR" or "https://git.example.org/REPO.git//DIR"`)
	errAuth = errors.New("a source has no password and no token: git finds them, as it does for you")
)

// ParseSource reads the address of a remote module. Its version, a constraint, is
// empty when there is none.
func ParseSource(text, version string) (*Source, error) {
	address, query, hasQuery := strings.Cut(text, "?")
	if strings.HasPrefix(address, "git::") {
		return nil, errors.New("the address of a Git repository is given without git:: before it")
	}
	scheme, rest, ok := strings.Cut(address, "://")
	if !ok {
		host, _, _ := strings.Cut(address, "/")
		switch {
		case strings.EqualFold(host, github):
			scheme, rest = "https", address
		case strings.Contains(host, "@"):
			return nil, errors.New("a repository reached with ssh is given as ssh://USER@HOST/PATH")
		case strings.Contains(address, "/"):
			return nil, fmt.Errorf("%w. tofa finds no module in a registry", errForm)
		default:
			return nil, errForm
		}
	}
	if scheme != "https" && scheme != "ssh" {
		return nil, errors.New("a repository is reached with https:// or ssh://, nothing else")
	}
	host, path, _ := strings.Cut(rest, "/")
	user := ""
	if before, after, ok := strings.Cut(host, "@"); ok {
		if scheme == "https" || !userPattern.MatchString(before) {
			return nil, errAuth
		}
		user, host = before+"@", after
	}
	repository, dir, hasDir := strings.Cut(path, "//")
	written := strings.TrimSuffix(repository, "/")
	named, err := parseName(host + "/" + written)
	if err != nil {
		return nil, err
	}
	source := &Source{Repository: named, URL: scheme + "://" + user + strings.ToLower(host) + "/" + written, Dir: strings.TrimSuffix(dir, "/")}
	if strings.HasPrefix(named, github+"/") && strings.Count(named, "/") != 2 {
		return nil, errors.New("a repository of GitHub is github.com/ORG/REPO, and one of its directories github.com/ORG/REPO//DIR")
	}
	if hasDir {
		for part := range strings.SplitSeq(source.Dir, "/") {
			if !dirPattern.MatchString(part) || part == "." || part == ".." {
				return nil, errors.New("what follows // is the path of a directory of the repository, such as //modules/nginx")
			}
		}
	}
	return source, source.choose(query, hasQuery, version)
}

// choose reads which version of a repository is asked for.
func (s *Source) choose(query string, hasQuery bool, version string) error {
	if !hasQuery {
		if version == "" {
			return errors.New(`a remote module needs a version, such as version = "~> 1.2", or a tag or a whole commit after its address, such as ?ref=v1.2.3`)
		}
		var err error
		s.Constraint, err = registry.ParseConstraint(version)
		return err
	}
	ref, ok := strings.CutPrefix(query, "ref=")
	switch {
	case !ok || strings.Contains(ref, "&"):
		return errors.New("what follows the ? of an address is ref=, with a tag or a whole commit")
	case version != "":
		return errors.New("a remote module has a version or a ref, not both")
	case !refPattern.MatchString(ref) || len(ref) > 200 || strings.Contains(ref, "..") || strings.HasSuffix(ref, "."):
		return errors.New("the ref of a module is a tag, such as v1.2.3, or a whole commit")
	}
	s.Ref = ref
	return nil
}

// IsLocal tells whether a source is a directory of this computer.
func IsLocal(source string) bool {
	return strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../")
}

// ParseName reads the name of a repository, or of all those whose name starts with
// it, such as github.com/org.
func ParseName(text string) (string, error) {
	name, err := parseName(strings.TrimSuffix(text, "/"))
	if err == nil && strings.HasPrefix(name, github+"/") && strings.Count(name, "/") > 2 {
		err = errName
	}
	return name, err
}

var errName = errors.New("the name of a repository, or of an organisation, is such as github.com/ORG/REPO or git.example.org/TEAM, without https://")

func parseName(text string) (string, error) {
	host, path, _ := strings.Cut(text, "/")
	host = strings.ToLower(host)
	path = strings.TrimSuffix(path, ".git")
	if !hostPattern.MatchString(host) {
		return "", errName
	}
	for part := range strings.SplitSeq(path, "/") {
		if !namePattern.MatchString(part) {
			return "", errName
		}
	}
	if host == github {
		// GitHub makes no difference between the two.
		path = strings.ToLower(path)
	}
	return host + "/" + path, nil
}
