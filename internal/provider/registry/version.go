// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package registry

import (
	"fmt"

	"github.com/hashicorp/go-version"
)

// Constraint tells which versions of a provider fit. The zero value accepts
// all of them, except those that come before a release.
type Constraint struct {
	text   string
	parsed version.Constraints
}

// ParseConstraint reads a constraint such as "~> 3.7, != 3.7.1".
func ParseConstraint(text string) (Constraint, error) {
	parsed, err := version.NewConstraint(text)
	if err != nil {
		return Constraint{}, fmt.Errorf("%q is not a version, such as 3.7.2, nor a constraint, such as ~> 3.7", text)
	}
	return Constraint{text: text, parsed: parsed}, nil
}

// String returns the constraint as it was written.
func (c Constraint) String() string { return c.text }

// Allows tells whether a version fits.
func (c Constraint) Allows(text string) bool {
	parsed, err := parseVersion(text)
	return err == nil && c.parsed.Check(parsed)
}

// names tells whether the constraint is about versions that come before a
// release, such as 4.0.0-beta1. The others are never chosen by themselves.
func (c Constraint) names(candidate *version.Version) bool {
	for _, one := range c.parsed {
		if one.Prerelease() && one.Check(candidate) {
			return true
		}
	}
	return false
}

// parseVersion reads a version in the only form that a registry gives. It is
// also the name of a directory.
func parseVersion(text string) (*version.Version, error) {
	parsed, err := version.NewSemver(text)
	if err != nil || parsed.String() != text {
		return nil, fmt.Errorf("%q is not a version such as 3.7.2", text)
	}
	return parsed, nil
}

// Newest returns the newest of the versions that fit all the constraints, empty
// when there is none.
func Newest(versions []string, constraints []Constraint) string {
	var newest *version.Version
candidates:
	for _, text := range versions {
		candidate, err := parseVersion(text)
		if err != nil || newest != nil && !candidate.GreaterThan(newest) {
			continue
		}
		wanted := candidate.Prerelease() == ""
		for _, constraint := range constraints {
			if !constraint.parsed.Check(candidate) {
				continue candidates
			}
			wanted = wanted || constraint.names(candidate)
		}
		if wanted {
			newest = candidate
		}
	}
	if newest == nil {
		return ""
	}
	return newest.String()
}
