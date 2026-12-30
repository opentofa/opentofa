// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"fmt"
	"slices"
	"strings"
)

// showAside names the machines that could not be reached, each one with what is set aside
// because of it.
func (p *Plan) showAside(text *strings.Builder) {
	for _, machine := range p.away {
		fmt.Fprintf(text, "%s: unreachable\n", machine.Name())
		for line := range strings.Lines(strings.TrimSpace(machine.Reason)) {
			fmt.Fprintf(text, "  %s\n", printable(strings.TrimSpace(line)))
		}
		for _, one := range p.aside {
			if one.Endpoint == machine.Endpoint {
				fmt.Fprintf(text, "  %s\n", p.tellAside(one, machine))
			}
		}
		text.WriteString("\n")
	}
}

func (p *Plan) tellAside(one Aside, machine Away) string {
	line := one.Address
	if one.Host != "" && !slices.Contains(machine.Hosts, "host."+one.Host) {
		line += " on " + one.Host
	}
	line += " is set aside"
	if one.Reason != "" {
		line += ": " + one.Reason
	}
	return line
}

// countAside tells that the plan is not complete, and is empty when it is.
func (p *Plan) countAside() string {
	if len(p.aside) == 0 {
		return ""
	}
	machines := "a machine that cannot be reached"
	if len(p.away) > 1 {
		machines = fmt.Sprintf("%d machines that cannot be reached", len(p.away))
	}
	return fmt.Sprintf("Not complete: %d set aside because of %s.\n", len(p.aside), machines)
}

type awayDescription struct {
	// Hosts are the names of the machine, and Address the one that ssh gets.
	Hosts   []string `json:"hosts"`
	Address string   `json:"address"`
	Reason  string   `json:"reason"`
}

type asideDescription struct {
	Address string `json:"address"`
	Host    string `json:"host,omitempty"`
	Reason  string `json:"reason"`
	// Unreachable is the address of the machine.
	Unreachable string `json:"unreachable"`
}

func (p *Plan) describeAside() (away []awayDescription, aside []asideDescription) {
	address := func(endpoint string) string { return strings.TrimSuffix(endpoint, ":0") }
	for _, one := range p.away {
		away = append(away, awayDescription{Hosts: append([]string{}, one.Hosts...), Address: address(one.Endpoint), Reason: one.Reason})
	}
	for _, one := range p.aside {
		reason := one.Reason
		if reason == "" {
			reason = "it is on this machine"
		}
		aside = append(aside, asideDescription{Address: one.Address, Host: one.Host, Reason: reason, Unreachable: address(one.Endpoint)})
	}
	return away, aside
}
