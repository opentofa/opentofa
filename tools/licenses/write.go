// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const rule = "--------------------------------------------------------------------------------"

// write lists the components, then each text once with those it covers.
func (l *inventory) write() ([]byte, error) {
	components := slices.SortedFunc(maps.Values(l.components), func(a, b *component) int {
		return cmp.Compare(a.name, b.name)
	})
	var out bytes.Buffer
	fmt.Fprintf(&out, `THIRD-PARTY LICENSES

The programs below contain code of the components that follow, each one under
its own license. The source code of each component, in the version that the
programs contain, is at its "Source" address: this is where to get the source
code of those under the Mozilla Public License 2.0 (MPL-2.0).

Programs:
`)
	for _, program := range l.programs {
		fmt.Fprintf(&out, "  %s\n", program)
	}
	type shared struct {
		content string
		origins []string
	}
	var texts []*shared
	for _, c := range components {
		if len(c.licenses) == 0 {
			return nil, fmt.Errorf("%s: no licence found", c)
		}
		var numbers []string
		for _, t := range c.texts {
			i := slices.IndexFunc(texts, func(other *shared) bool { return other.content == t.content })
			if i < 0 {
				i = len(texts)
				texts = append(texts, &shared{content: t.content})
			}
			texts[i].origins = append(texts[i].origins, c.String()+": "+t.origin)
			numbers = append(numbers, fmt.Sprintf("[%d]", i+1))
		}
		slices.Sort(c.licenses)
		fmt.Fprintf(&out, "\n%s\n  License: %s\n  Texts:   %s\n  Source:  %s\n  In:      %s\n", c,
			strings.Join(c.licenses, " AND "), strings.Join(numbers, " "), c.source, strings.Join(c.programs, ", "))
	}
	for i, t := range texts {
		fmt.Fprintf(&out, "\n%s\n[%d]\n", rule, i+1)
		for _, origin := range t.origins {
			fmt.Fprintf(&out, "  %s\n", origin)
		}
		fmt.Fprintf(&out, "%s\n\n%s\n", rule, t.content)
	}
	return out.Bytes(), nil
}
