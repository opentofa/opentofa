// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

// tunnelRoot is the type of the blocks of the tunnels, and the start of the
// references to them.
const tunnelRoot = "tunnel"

// Tunnel is an address of this computer that leads, through a host, to one that
// this host reaches. Only the configurations of the providers use it.
type Tunnel struct {
	Name  string
	Range hcl.Range

	host    hcl.Expression
	address hcl.Expression
}

// Address is the name of the tunnel in a reference.
func (t *Tunnel) Address() string { return tunnelRoot + "." + t.Name }

// TunnelOpener is an Engine that opens tunnels.
type TunnelOpener interface {
	// Tunnel returns the address of this computer that leads to the target of a
	// tunnel, seen from its host. It is not known when ok is false.
	Tunnel(tunnel *Tunnel, host *Host, target string) (address string, ok bool, err error)
}

func (c *Config) decodeTunnel(block *hcl.Block) hcl.Diagnostics {
	content, diags := block.Body.Content(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "host", Required: true}, {Name: "address", Required: true}}})
	if diags.HasErrors() {
		return diags
	}
	tunnel := &Tunnel{Name: block.Labels[0], Range: block.DefRange, host: content.Attributes["host"].Expr, address: content.Attributes["address"].Expr}
	if previous, ok := c.Tunnels[tunnel.Name]; ok {
		return append(diags, duplicate(tunnel.Address(), tunnel.Range, previous.Range))
	}
	c.Tunnels[tunnel.Name] = tunnel
	return diags
}

// addTunnels adds the nodes of the tunnels.
func (r *resolver) addTunnels() hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(r.Tunnels)) {
		tunnel := r.Tunnels[name]
		host, ok := linkOf(tunnel.host)
		if !ok || !r.isHost(host) {
			diags = append(diags, invalidHost(tunnel.host))
			continue
		}
		used := []hcl.Expression{tunnel.address}
		r.nodes[tunnel.Address()] = node{
			declared:    tunnel.Range,
			expressions: used,
			links:       []link{host},
			evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
				block, _ := target(host.block)
				r.inherited[tunnel.Address()] = union(r.inherited[block], r.dependencies(known, used))
				return r.openTunnel(known, tunnel, host)
			},
		}
	}
	return diags
}

// openTunnel returns the value of a tunnel, which is unknown when nothing is to
// be reached, or when where it goes is not known yet.
func (r *resolver) openTunnel(known scope, tunnel *Tunnel, through link) (cty.Value, hcl.Diagnostics) {
	unknown := cty.ObjectVal(map[string]cty.Value{"host": cty.UnknownVal(cty.String), "port": cty.UnknownVal(cty.Number), "address": cty.UnknownVal(cty.String)})
	hostName, diags := r.hostOf(known, through)
	value, valueDiags := known.of(tunnel.address)
	if !valueDiags.HasErrors() {
		value, valueDiags = convertTo(value, cty.String, tunnel.address)
	}
	if !valueDiags.HasErrors() {
		value, valueDiags = shown(value, tunnel.address)
	}
	if !valueDiags.HasErrors() && value.IsKnown() && !validTarget(value) {
		valueDiags = invalid(tunnel.address, `The address of a tunnel is a name or an IP address, as the host sees it, then a port, such as "127.0.0.1:6443" or "[::1]:6443".`)
	}
	opener, ok := r.engine.(TunnelOpener)
	host := r.Hosts[hostName]
	if diags = append(diags, valueDiags...); diags.HasErrors() || !ok || host == nil || !value.IsKnown() {
		return unknown, diags
	}
	address, ok, err := opener.Tunnel(tunnel, host, value.AsString())
	if err != nil {
		return unknown, hcl.Diagnostics{{
			Severity: hcl.DiagError, Summary: "Cannot open " + tunnel.Address(), Detail: err.Error() + ".", Subject: tunnel.Range.Ptr(),
		}}
	}
	if !ok {
		return unknown, diags
	}
	name, port, _ := net.SplitHostPort(address)
	number, _ := strconv.Atoi(port)
	return cty.ObjectVal(map[string]cty.Value{"host": cty.StringVal(name), "port": cty.NumberIntVal(int64(number)), "address": cty.StringVal(address)}), diags
}

// validTarget checks where a tunnel goes. Neither a path nor another separator can
// get to the command line of ssh.
func validTarget(value cty.Value) bool {
	if value.IsNull() {
		return false
	}
	host, port, err := net.SplitHostPort(value.AsString())
	if err != nil {
		return false
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return false
	}
	if strings.Contains(host, ":") {
		return net.ParseIP(host) != nil
	}
	return host != "" && !strings.HasPrefix(host, "-") && !strings.ContainsFunc(host, func(one rune) bool {
		return one != '.' && one != '-' && one != '_' && (one < '0' || one > '9') && (one < 'a' || one > 'z') && (one < 'A' || one > 'Z')
	})
}

// checkTunnelUse refuses a tunnel anywhere but in the configuration of a provider:
// its port is another one each time, and would be a change.
func checkTunnelUse(from, to string, subject hcl.Range) hcl.Diagnostics {
	if !strings.HasPrefix(to, tunnelRoot+".") || strings.HasPrefix(from, providerNode("")) {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Invalid reference",
		Detail:   fmt.Sprintf("Only a provider block can use %s, without a local value in between: its port is another one at each run, and it ends with the command.", to),
		Subject:  &subject,
	}}
}

// tunnelsOf returns the names of the tunnels that references name.
func tunnelsOf(references []hcl.Traversal) []string {
	var names []string
	for _, reference := range references {
		address, _ := target(reference)
		if name, ok := strings.CutPrefix(address, tunnelRoot+"."); ok {
			names = append(names, name)
		}
	}
	return union(names)
}
