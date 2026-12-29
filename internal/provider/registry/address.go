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

// Address is the name of a published provider.
type Address struct {
	Host, Namespace, Type string
}

// The parts of an address are also names of directories.
var (
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?$`)
	partPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
)

// ParseAddress reads an address such as hashicorp/random, whose registry may
// come first.
func ParseAddress(text string) (Address, error) {
	parts := strings.Split(strings.ToLower(text), "/")
	if len(parts) == 2 {
		parts = append([]string{DefaultHost}, parts...)
	}
	if len(parts) != 3 || !hostPattern.MatchString(parts[0]) || !partPattern.MatchString(parts[1]) || !partPattern.MatchString(parts[2]) {
		return Address{}, fmt.Errorf("%q is not the address of a published provider, such as hashicorp/random or registry.example.com/org/name", text)
	}
	return Address{Host: parts[0], Namespace: parts[1], Type: parts[2]}, nil
}

// String returns the whole address, with its registry.
func (a Address) String() string { return a.Host + "/" + a.Namespace + "/" + a.Type }

// Short returns the address without the default registry.
func (a Address) Short() string { return strings.TrimPrefix(a.String(), DefaultHost+"/") }

// program is the start of the names of the program and of the archives.
func (a Address) program() string { return "terraform-provider-" + a.Type }
