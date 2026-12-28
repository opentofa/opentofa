// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"

	"github.com/opentofa/opentofa/internal/graph"
)

// node is a declaration that references can name.
type node struct {
	declared hcl.Range
	// expressions are evaluated to get the value of the declaration.
	expressions []hcl.Expression
	// links name other declarations without using their value.
	links []hcl.Traversal
	// evaluate computes the value once every reference has one.
	evaluate func(scope) (cty.Value, hcl.Diagnostics)
}

// resolve checks the references between the declarations and computes their
// values, each one after those it refers to.
func (c *Config) resolve() hcl.Diagnostics {
	nodes, diags := c.nodes()
	dependencies := graph.New()
	targets := map[string][]string{}
	for _, address := range slices.Sorted(maps.Keys(nodes)) {
		references := slices.Clone(nodes[address].links)
		for _, expr := range nodes[address].expressions {
			references = append(references, expr.Variables()...)
		}
		dependencies.Add(address)
		for _, reference := range references {
			target, ok := target(reference)
			if !ok {
				diags = append(diags, invalidReference(reference.SourceRange()))
				continue
			}
			if _, ok := nodes[target]; !ok {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Unknown reference",
					Detail:   target + " is not declared.",
					Subject:  reference.SourceRange().Ptr(),
				})
				continue
			}
			dependencies.Add(address, target)
			targets[address] = append(targets[address], target)
		}
	}
	if diags.HasErrors() {
		return diags
	}

	order, err := dependencies.Order()
	if err != nil {
		var cycle *graph.CycleError
		if !errors.As(err, &cycle) {
			panic(err) // Order returns no other error.
		}
		return append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Dependency cycle",
			Detail:   strings.Join(append(cycle.Nodes, cycle.Nodes[0]), " -> ") + ".",
			Subject:  nodes[cycle.Nodes[0]].declared.Ptr(),
		})
	}
	known := scope{values: map[string]cty.Value{}, functions: functions(c.dir)}
	for _, address := range order {
		value, valueDiags := nodes[address].evaluate(known)
		diags = append(diags, valueDiags...)
		known.values[address] = value
	}
	c.setDependencies(order, targets)
	return diags
}

// setDependencies gives the resources, visited in order, the resources they
// depend on. The other declarations pass on their own dependencies.
func (c *Config) setDependencies(order []string, targets map[string][]string) {
	inherited := map[string][]string{}
	for _, address := range order {
		var resources []string
		for _, target := range targets[address] {
			if _, ok := c.Resources[target]; ok {
				resources = append(resources, target)
			} else {
				resources = append(resources, inherited[target]...)
			}
		}
		slices.Sort(resources)
		resources = slices.Compact(resources)
		inherited[address] = resources
		if resource, ok := c.Resources[address]; ok {
			resource.Dependencies = resources
			c.Order = append(c.Order, address)
		}
		if action, ok := c.Actions[address]; ok {
			action.Dependencies = resources
		}
	}
}

func (c *Config) nodes() (map[string]node, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	nodes := map[string]node{}
	for _, variable := range c.Variables {
		nodes[variable.Address()] = node{declared: variable.Range, evaluate: variable.evaluate}
	}
	for _, local := range c.Locals {
		nodes[local.Address()] = node{
			declared:    local.Range,
			expressions: []hcl.Expression{local.Expr},
			evaluate:    local.evaluate,
		}
	}
	for _, host := range c.Hosts {
		nodes[host.Address()] = node{
			declared:    host.Range,
			expressions: expressions(host.Attributes),
			evaluate:    host.evaluate,
		}
	}
	for _, address := range slices.Sorted(maps.Keys(c.Resources)) {
		resourceNode, nodeDiags := c.Resources[address].node()
		diags = append(diags, nodeDiags...)
		nodes[address] = resourceNode
	}
	for _, address := range slices.Sorted(maps.Keys(c.Actions)) {
		action := c.Actions[address]
		actionNode, nodeDiags := action.node()
		diags = append(diags, nodeDiags...)
		nodes[address] = actionNode
		if len(actionNode.links) > 0 {
			for _, link := range actionNode.links[1:] {
				trigger, _ := target(link)
				action.Triggers = append(action.Triggers, trigger)
			}
		}
	}
	return nodes, diags
}

func (r *Resource) node() (node, hcl.Diagnostics) {
	links, diags := r.links()
	used := expressions(r.Attributes)
	if r.privileged != nil {
		used = append(used, r.privileged)
	}
	return node{declared: r.Range, expressions: used, links: links, evaluate: r.evaluate}, diags
}

func (v *Variable) evaluate(scope) (cty.Value, hcl.Diagnostics) {
	value := cty.UnknownVal(v.Type)
	if v.Input != cty.NilVal {
		value = v.Input
	} else if v.Default != cty.NilVal {
		value = v.Default
	}
	if v.Sensitive {
		value = value.Mark(sensitive)
	}
	return value, nil
}

func (l *Local) evaluate(known scope) (cty.Value, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	l.Value, diags = known.of(l.Expr)
	return l.Value, diags
}

func (h *Host) evaluate(known scope) (cty.Value, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	attributes := map[string]cty.Value{
		"connection": cty.StringVal(ConnectionSSH),
		"address":    cty.NullVal(cty.String),
		"user":       cty.NullVal(cty.String),
		"port":       cty.NullVal(cty.Number),
	}
	for _, name := range slices.Sorted(maps.Keys(h.Attributes)) {
		expr := h.Attributes[name].Expr
		value, valueDiags := known.of(expr)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, attributes[name].Type(), expr)
		}
		if !valueDiags.HasErrors() {
			value, valueDiags = shown(value, expr)
		}
		if !valueDiags.HasErrors() {
			valueDiags = checkHost(name, value, expr)
		}
		diags = append(diags, valueDiags...)
		attributes[name] = value
	}
	connection := attributes["connection"]
	if _, ok := h.Attributes["address"]; !ok && connection.RawEquals(cty.StringVal(ConnectionSSH)) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Missing address",
			Detail:   `A host needs an address, unless its connection is "local".`,
			Subject:  h.Range.Ptr(),
		})
	}
	h.Value = cty.ObjectVal(attributes)
	return h.Value, diags
}

// shown refuses a sensitive value where it would be shown.
func shown(value cty.Value, expr hcl.Expression) (cty.Value, hcl.Diagnostics) {
	if !IsSensitive(value) {
		return value, nil
	}
	return cty.UnknownVal(value.Type()), hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Sensitive value",
		Detail:   "This argument is shown and saved with the resource: it cannot use a sensitive value.",
		Subject:  expr.Range().Ptr(),
	}}
}

// checkHost checks the value of an argument of a host, already of its type.
func checkHost(name string, value cty.Value, expr hcl.Expression) hcl.Diagnostics {
	if !value.IsKnown() {
		return nil
	}
	var problem string
	switch {
	case name == "connection" && (value.IsNull() || value.AsString() != ConnectionSSH && value.AsString() != ConnectionLocal):
		problem = `The connection to a host is "ssh" or "local".`
	case name == "address" && (value.IsNull() || value.AsString() == ""):
		problem = "The address of a host cannot be empty."
	case name == "port" && !value.IsNull():
		port := value.AsBigFloat()
		if number, _ := port.Int64(); !port.IsInt() || number < 1 || number > 65535 {
			problem = "A port is a whole number from 1 to 65535."
		}
	}
	if problem == "" {
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Invalid value",
		Detail:   problem,
		Subject:  expr.Range().Ptr(),
	}}
}

func (r *Resource) evaluate(known scope) (cty.Value, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	attributes := map[string]cty.Value{}
	for _, name := range slices.Sorted(maps.Keys(r.Attributes)) {
		value, valueDiags := known.of(r.Attributes[name].Expr)
		diags = append(diags, valueDiags...)
		attributes[name] = value
	}
	r.Value = cty.ObjectVal(attributes)
	if r.privileged != nil {
		value, valueDiags := known.of(r.privileged)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.Bool, r.privileged)
		}
		if !valueDiags.HasErrors() {
			value, valueDiags = shown(value, r.privileged)
		}
		diags = append(diags, valueDiags...)
		if !value.IsNull() {
			r.Privileged = value
		}
	}
	return r.Value, diags
}

// links returns the host of the resource and the resources of depends_on.
func (r *Resource) links() ([]hcl.Traversal, hcl.Diagnostics) {
	host, hostDiags := hcl.AbsTraversalForExpr(r.Host)
	if hostDiags.HasErrors() || len(host) != 2 || host.RootName() != "host" {
		return nil, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Invalid host",
			Detail:   "The host of a resource is a reference to a host, such as host.web1.",
			Subject:  r.Host.Range().Ptr(),
		}}
	}
	if name, ok := host[1].(hcl.TraverseAttr); ok {
		r.HostName = name.Name
	}
	links := []hcl.Traversal{host}
	if r.DependsOn == nil {
		return links, nil
	}
	items, diags := hcl.ExprList(r.DependsOn)
	for _, item := range items {
		resource, itemDiags := hcl.AbsTraversalForExpr(item)
		if itemDiags.HasErrors() || len(resource) != 2 || reserved[resource.RootName()] {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid dependency",
				Detail:   "This is a list of references to resources, such as file.motd.",
				Subject:  item.Range().Ptr(),
			})
			continue
		}
		links = append(links, resource)
	}
	return links, diags
}

// scope is what an expression can use: the values of the declarations, by
// address, and the functions.
type scope struct {
	values    map[string]cty.Value
	functions map[string]function.Function
}

// of evaluates an expression whose references all have a value. The result
// is unknown when the evaluation fails, so that a mistake is reported once.
func (s scope) of(expr hcl.Expression) (cty.Value, hcl.Diagnostics) {
	roots := map[string]map[string]cty.Value{}
	for _, reference := range expr.Variables() {
		address, _ := target(reference)
		root, name, _ := strings.Cut(address, ".")
		if roots[root] == nil {
			roots[root] = map[string]cty.Value{}
		}
		roots[root][name] = s.values[address]
	}
	context := &hcl.EvalContext{Variables: map[string]cty.Value{}, Functions: s.functions}
	for root, names := range roots {
		context.Variables[root] = cty.ObjectVal(names)
	}
	value, diags := expr.Value(context)
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	return value, diags
}

// target returns the address of the declaration a reference names.
func target(reference hcl.Traversal) (string, bool) {
	if len(reference) < 2 {
		return "", false
	}
	name, ok := reference[1].(hcl.TraverseAttr)
	if !ok {
		return "", false
	}
	return reference.RootName() + "." + name.Name, true
}

func invalidReference(subject hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Invalid reference",
		Detail:   "A reference is var.NAME, local.NAME, host.NAME or, for a resource, TYPE.NAME.",
		Subject:  &subject,
	}
}

func expressions(attributes hcl.Attributes) []hcl.Expression {
	list := make([]hcl.Expression, 0, len(attributes))
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		list = append(list, attributes[name].Expr)
	}
	return list
}
