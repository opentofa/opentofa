// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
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
