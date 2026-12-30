// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package registry installs the providers that a registry of Terraform or
// OpenTofu publishes, once checked, and finds them again.
package registry

import (
	"fmt"
	"regexp"
	"strings"
)

// DefaultHost is the registry of a source that names none.
const DefaultHost = "registry.opentofu.org"

// GitHub is the host of the providers that the releases of a repository have,
// without any registry.
const GitHub = "github.com"

// Address is the name of a published provider.
type Address struct {
	Host, Namespace, Type string
	// Repository is the one of GitHub whose releases have the provider, empty for a
	// provider of a registry. The type is empty as long as its name does not give it.
	Repository string
}

// The parts of an address are also names of directories.
var (
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?$`)
	partPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	// repositoryPattern is for a repository of GitHub.
	repositoryPattern = regexp.MustCompile(`^[a-z0-9_][a-z0-9._-]*$`)
)

// ParseAddress reads an address such as hashicorp/random, whose registry may
// come first, or github.com/org/repository.
func ParseAddress(text string) (Address, error) {
	if rest, ok := strings.CutPrefix(strings.ToLower(text), GitHub+"/"); ok {
		return parseRepository(rest)
	}
	parts := strings.Split(strings.ToLower(text), "/")
	if len(parts) == 2 {
		parts = append([]string{DefaultHost}, parts...)
	}
	if len(parts) != 3 || !hostPattern.MatchString(parts[0]) || !partPattern.MatchString(parts[1]) || !partPattern.MatchString(parts[2]) {
		return Address{}, fmt.Errorf("%q is not the address of a published provider, such as hashicorp/random or registry.example.com/org/name", text)
	}
	return Address{Host: parts[0], Namespace: parts[1], Type: parts[2]}, nil
}

// parseRepository reads what follows github.com/. The name of the provider is the one of
// a repository such as terraform-provider-name, or comes after //.
func parseRepository(text string) (Address, error) {
	path, name, named := strings.Cut(text, "//")
	owner, repository, _ := strings.Cut(path, "/")
	repository = strings.TrimSuffix(repository, ".git")
	if !partPattern.MatchString(owner) || !repositoryPattern.MatchString(repository) || named && !partPattern.MatchString(name) {
		return Address{}, fmt.Errorf("%q is not a repository of GitHub that has a provider, such as github.com/ORG/REPO", GitHub+"/"+text)
	}
	address := Address{Host: GitHub, Namespace: owner, Repository: repository, Type: name}
	if usual := strings.TrimPrefix(repository, programStart); !named && usual != repository && partPattern.MatchString(usual) {
		address.Type = usual
	}
	return address, nil
}

// Named returns the address with a name for the provider, unless it has one.
func (a Address) Named(name string) (Address, error) {
	if a.Type != "" {
		return a, nil
	}
	if a.Type = name; !partPattern.MatchString(name) {
		return a, fmt.Errorf("%q cannot be the name of a provider of %s: it has small letters, digits and dashes", name, a.Origin())
	}
	return a, nil
}

// Origin returns the repository of GitHub that has the provider, such as
// github.com/org/repository, empty for a provider of a registry.
func (a Address) Origin() string {
	if a.Repository == "" {
		return ""
	}
	return a.Host + "/" + a.Namespace + "/" + a.Repository
}

// Covers tells whether an address is another one, or the repository that has it.
func (a Address) Covers(other Address) bool {
	return a == other || a.Repository != "" && a.Type == "" && a.Origin() == other.Origin()
}

// String returns the whole address, with its registry.
func (a Address) String() string {
	switch {
	case a.Repository == "":
		return a.Host + "/" + a.Namespace + "/" + a.Type
	case a.Type == "" || a.Repository == a.program():
		return a.Origin()
	}
	return a.Origin() + "//" + a.Type
}

// Short returns the address without the default registry.
func (a Address) Short() string { return strings.TrimPrefix(a.String(), DefaultHost+"/") }

// program is the start of the names of the program and of the archives.
func (a Address) program() string { return programStart + a.Type }

const programStart = "terraform-provider-"
