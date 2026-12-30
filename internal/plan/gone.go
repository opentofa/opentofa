// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/config"
)

// goneHosts are the hosts of a block that are no longer declared, and whose resources the
// plan takes away.
type goneHosts struct {
	// Block is the address of the block, without any key.
	Block string `json:"block"`
	// Hosts are their names, and Known is the number of hosts of the block that the state
	// has, with those that stay.
	Hosts []string `json:"hosts"`
	Known int      `json:"known"`
}

// findGone returns the hosts that leave with this plan, by block. A machine that is still
// declared under another name does not leave.
func (p *Plan) findGone() []goneHosts { return p.gone(false) }

// gone returns the hosts that leave, or all those of their blocks that are to leave, also
// without this plan.
func (p *Plan) gone(all bool) []goneHosts {
	if p.state == nil || p.configuration == nil || p.options.RefreshOnly || p.options.Destroy {
		return nil
	}
	declared := map[string]bool{}
	for _, host := range p.configuration.Hosts {
		if at, known := reach(host); known {
			declared[at.Endpoint()] = true
		}
	}
	leaving := map[string]bool{}
	for _, change := range p.Changes {
		recorded := change.Recorded
		if recorded == nil || change.operation != nil || change.onlyRecords {
			continue
		}
		switch change.Action {
		case Delete, Forget, Replace:
			if p.configuration.Hosts[recorded.Host] == nil && !declared[lastHost(p.configuration, recorded).Endpoint()] {
				leaving[recorded.Host] = true
			}
		}
	}
	if len(leaving) == 0 {
		return nil
	}
	if all {
		touched := map[string]bool{}
		for name := range leaving {
			touched[config.BlockOf(name)] = true
		}
		for _, recorded := range p.state.Resources {
			if p.configuration.Hosts[recorded.Host] == nil && touched[config.BlockOf(recorded.Host)] && !declared[lastHost(p.configuration, recorded).Endpoint()] {
				leaving[recorded.Host] = true
			}
		}
	}
	blocks := map[string]*goneHosts{}
	seen := map[string]bool{}
	for _, recorded := range p.state.Resources {
		if seen[recorded.Host] {
			continue
		}
		seen[recorded.Host] = true
		name := config.BlockOf(recorded.Host)
		if blocks[name] == nil {
			blocks[name] = &goneHosts{Block: "host." + name}
		}
		blocks[name].Known++
		if leaving[recorded.Host] {
			blocks[name].Hosts = append(blocks[name].Hosts, recorded.Host)
		}
	}
	var list []goneHosts
	for _, block := range blocks {
		if len(block.Hosts) > 0 {
			slices.Sort(block.Hosts)
			list = append(list, *block)
		}
	}
	slices.SortFunc(list, func(a, b goneHosts) int { return strings.Compare(a.Block, b.Block) })
	return list
}

// maxNamed is the number of hosts that a line names.
const maxNamed = 10

// text names the hosts, and tells how many there are of them in the block.
func (g goneHosts) text() string {
	names := g.Hosts
	more := ""
	if len(names) > maxNamed {
		more = fmt.Sprintf(" and %d more", len(names)-maxNamed)
		names = names[:maxNamed]
	}
	named := printable(strings.Join(names, ", ")) + more
	if g.Known == len(g.Hosts) && g.Known > 1 {
		return fmt.Sprintf("ALL %d hosts of %s: %s", g.Known, g.Block, named)
	}
	return fmt.Sprintf("%d of the %d hosts of %s: %s", len(g.Hosts), g.Known, g.Block, named)
}

// showGone tells which hosts leave: their resources are among the changes, where they can
// be missed.
func (p *Plan) showGone(text *strings.Builder) {
	gone := p.findGone()
	if len(gone) == 0 {
		return
	}
	text.WriteString("No longer declared, with their resources:\n")
	for _, block := range gone {
		fmt.Fprintf(text, "  %s\n", block.text())
	}
	text.WriteString("\n")
}

// refuseGone refuses a plan that takes more hosts away from a block than its max_removed
// allows: an inventory that answers a part of the hosts, or none, must not empty the others.
func (p *Plan) refuseGone() hcl.Diagnostics {
	var diags hcl.Diagnostics
	// With targets, it counts what a plan of everything would: several plans of a few resources
	// would otherwise take away what it refuses.
	for _, block := range p.gone(p.engine != nil && p.engine.choice.hasTargets()) {
		limit, ok := p.configuration.MaxRemoved[strings.TrimPrefix(block.Block, "host.")]
		if !ok {
			continue
		}
		if !limit.Known {
			diags = append(diags, failure("Too many hosts leave", fmt.Errorf("max_removed is not known yet, and these are no longer declared: %s", block.text()), limit.Range.Ptr()))
			continue
		}
		allowed := Limit{Number: limit.Number, Percent: limit.Percent}
		if !allowed.allows(len(block.Hosts), block.Known) {
			diags = append(diags, failure("Too many hosts leave", fmt.Errorf("these are no longer declared, and max_removed allows %s: %s. Look at what gives the hosts first: an inventory may have answered a part of them. If they must leave, raise max_removed, or stop managing them without changing them, with tofa state rm host.NAME", allowed, block.text()), limit.Range.Ptr()))
		}
	}
	return diags
}
