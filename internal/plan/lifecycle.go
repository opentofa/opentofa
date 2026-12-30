// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// rulesOf returns the rules of what is no longer declared: those of its block, if the
// files still have it. Otherwise, the state only tells whether the object is spared.
func (p *Plan) rulesOf(address string, spared bool) config.Rules {
	if rule, ok, _ := p.rules.Of(address); ok {
		return rule.Rules
	}
	return config.Rules{Spared: spared}
}

// protected refuses those of the changes that delete an object whose block has
// prevent_destroy.
func (p *Plan) protected(changes []*Change) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, change := range changes {
		loss := change.loss()
		if loss == "" {
			continue
		}
		rule, _, unread := p.rules.Of(change.Address)
		if unread.HasErrors() {
			diags = append(diags, failure("Cannot tell whether an object is protected", fmt.Errorf("%s, and its module cannot be read: %w", loss, withoutPosition(unread)), nil))
		} else if rule.PreventDestroy {
			diags = append(diags, failure("Protected object", errProtected(loss), rule.Range.Ptr()))
		}
	}
	return diags
}

func errProtected(loss string) error {
	return fmt.Errorf("%s, and its lifecycle has prevent_destroy = true. Remove this setting to allow it, or stop managing the object without deleting it, with tofa state rm", loss)
}

// loss tells which object a change deletes, empty for none.
func (c *Change) loss() string {
	switch {
	case c.Actual.Loses() != "":
		return fmt.Sprintf("%s would erase %s", c.Address, c.erased())
	case c.rules.Spared:
	case c.object != nil && c.object.action == Replace && c.object.recorded.Unfinished:
		return c.Address + " would be deleted and made again, as its creation failed"
	case c.object != nil && c.object.action == Replace:
		return fmt.Sprintf("%s would be deleted and made again, %s", c.Address, why(c.object.asked, c.object.causes, " "))
	case c.inPlace:
		return fmt.Sprintf("%s would be deleted and made again, %s", c.Address, why(c.asked, c.replacedBy, " "))
	case c.Previous != nil:
		return fmt.Sprintf("%s would be deleted from %s (%s), as it is declared elsewhere", c.Address, c.Recorded.Host, printable(c.Previous.Attributes[c.kind.Key()]))
	case c.Action == Delete:
		return c.Address + " would be deleted"
	}
	return ""
}
