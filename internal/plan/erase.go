// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// recognise gives a place what its type needs to recognise an object, if it does so.
func (p *place) recognise(kind resource.Type, wanted *resource.Object, recorded *state.Resource) {
	if _, ok := kind.(resource.Recogniser); !ok {
		return
	}
	p.wanted, p.known = wanted, nil
	if recorded != nil {
		p.known = recorded.Attributes
	}
}

// checkCreateOnly refuses to leave as it is, and to manage, an object that is not the
// one that tofa made.
func checkCreateOnly(t target) hcl.Diagnostics {
	if _, ok := t.kind.(resource.Recogniser); !ok || t.declared.CreateOnly.IsNull() || t.declared.CreateOnly.IsKnown() && t.declared.CreateOnly.False() {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Invalid create_only",
		Detail:   fmt.Sprintf("A %s that already holds something is refused, or erased as it was agreed: it has no create_only.", t.declared.Type),
		Subject:  t.declared.Range.Ptr(),
	}}
}

// erased tells what a change erases: the name of the object, and what it holds.
func (c *Change) erased() string {
	return printable(fmt.Sprintf("%s (%s)", c.Actual.Attributes[c.kind.Key()], c.Actual.Loses()))
}

// summaryOfErased names what is erased, next to the question of the apply.
func (p *Plan) summaryOfErased() string {
	var list []string
	for _, change := range p.Changes {
		if change.Actual.Loses() != "" {
			list = append(list, change.Address)
		}
	}
	if len(list) == 0 {
		return ""
	}
	return ", and ERASES what these hold: " + strings.Join(list, ", ")
}
