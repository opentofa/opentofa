// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import "strings"

// neededMark starts, in the lists of what a declaration depends on, the address of what
// it only comes from: a data source, or what gives the instances of its block. The
// resource does not wait for the change of these ones, but means nothing without them.
const neededMark = "needed "

// needed marks addresses.
func needed(addresses []string) []string {
	var marked []string
	for _, address := range addresses {
		marked = append(marked, neededMark+strings.TrimPrefix(address, neededMark))
	}
	return marked
}

// split separates the resources to wait for from the others.
func split(addresses []string) (dependencies, needs []string) {
	for _, address := range addresses {
		if name, ok := strings.CutPrefix(address, neededMark); ok {
			needs = append(needs, name)
		} else {
			dependencies = append(dependencies, address)
		}
	}
	return dependencies, needs
}

// depend sets what a resource depends on.
func (r *Resource) depend(addresses []string) {
	r.Dependencies, r.Needs = split(addresses)
}

// instancesNeed returns what the number of instances of a block comes from.
func (r *resolver) instancesNeed(known scope, times repetition) []string {
	return needed(r.dependencies(known, times.expressions()))
}

// gives returns what depends on a data source also depends on.
func (r *Resource) gives() []string {
	return union([]string{neededMark + r.Address()}, r.Dependencies, needed(r.Needs))
}
