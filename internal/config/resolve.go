// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"

	"github.com/opentofa/opentofa/internal/graph"
)

// node is a block, or a local value, that references can name.
type node struct {
	declared hcl.Range
	// repetition gives a meaning to each and to count in the expressions.
	repetition repetition
	// expressions are evaluated to get the value of the declaration.
	expressions []hcl.Expression
	// selves holds the ranges of the references to self that have a meaning.
	selves map[hcl.Range]bool
	// links name other declarations without using their value.
	links []link
	// references are those of the blocks that are not expressions, and after the
	// nodes to evaluate before this one without a reference.
	references []hcl.Traversal
	after      []string
	// evaluate computes the value once every reference has one.
	evaluate func(scope) (cty.Value, hcl.Diagnostics)
}

// resolver computes the values of the declarations. The hosts, the resources
// and the actions are blocks at first; it gives the configuration their
// instances.
type resolver struct {
	*Config
	caller
	nodes map[string]node
	known scope
	// instances holds the addresses of the instances of each block that is a
	// resource or a module, and inherited the resources that each other
	// declaration depends on.
	instances map[string][]string
	inherited map[string][]string
	// ofHost holds what each instance of a host depends on, by name.
	ofHost map[string][]string
	// members holds the resources to wait for of each instance of a module.
	members map[string][]string
	// data holds the addresses of the data sources, those of the modules included.
	data []string
	// called holds the resolver of each instance of a module, by address.
	called map[string]*resolver
}

// resolve checks the references between the declarations and computes their
// values, each one after those it refers to.
func (c *Config) resolve(engine Engine) hcl.Diagnostics {
	c.resolver = newResolver(c, caller{engine: engine, sources: map[string]*Source{}, external: map[string]bool{}})
	return c.resolver.run()
}

func newResolver(c *Config, given caller) *resolver {
	r := &resolver{
		Config:    c,
		caller:    given,
		nodes:     map[string]node{},
		known:     scope{values: map[string]cty.Value{}, functions: functions(c.dir, c.parser.text)},
		instances: map[string][]string{},
		inherited: map[string][]string{},
		ofHost:    map[string][]string{},
		members:   map[string][]string{},
		called:    map[string]*resolver{},
	}
	maps.Copy(r.inherited, given.inherited)
	if r.conditions == nil {
		r.conditions = &Conditions{results: map[Moment]*Result{}}
	}
	c.Conditions = r.conditions
	return r
}

func (r *resolver) run() hcl.Diagnostics {
	diags := r.addNodes()
	order, orderDiags := r.order()
	slices.Sort(r.Unset)
	diags = append(diags, orderDiags...)
	if diags.HasErrors() {
		return diags
	}
	for _, address := range order {
		value, valueDiags := r.nodes[address].evaluate(r.known)
		diags = append(diags, valueDiags...)
		r.known.values[address] = value
	}
	return diags
}

// order checks the references and returns the addresses of the nodes, each one
// after those it refers to.
func (r *resolver) order() ([]string, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	dependencies := graph.New()
	used := map[string]bool{}
	for _, address := range slices.Sorted(maps.Keys(r.nodes)) {
		current := r.nodes[address]
		// Inside the block, each and count have a meaning; not in the
		// expressions that define them.
		references := map[bool][]hcl.Traversal{true: slices.Clone(current.references)}
		for _, expr := range current.expressions {
			references[true] = append(references[true], expr.Variables()...)
		}
		for _, l := range current.links {
			references[true] = append(references[true], l.block)
			if l.key != nil {
				references[true] = append(references[true], l.key.Variables()...)
			}
		}
		for _, expr := range current.repetition.expressions() {
			references[false] = append(references[false], expr.Variables()...)
		}
		dependencies.Add(address)
		for _, before := range current.after {
			if _, ok := r.nodes[before]; ok {
				dependencies.Add(address, before)
			}
		}
		for _, inside := range []bool{false, true} {
			for _, reference := range references[inside] {
				if reference.RootName() == actionRoot && !isLink(current.links, reference) {
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid reference",
						Detail:   "An action has no value: only depends_on names it.",
						Subject:  reference.SourceRange().Ptr(),
					})
					continue
				}
				if name := reference.RootName(); name == "each" || name == "count" {
					if !inside || !current.repetition.provides(name) {
						diags = append(diags, &hcl.Diagnostic{
							Severity: hcl.DiagError,
							Summary:  "Invalid reference",
							Detail:   map[string]string{"each": "each is only known inside a block that has for_each.", "count": "count is only known inside a block that has count."}[name],
							Subject:  reference.SourceRange().Ptr(),
						})
					}
					continue
				}
				if current.selves[reference.SourceRange()] {
					continue
				}
				target, ok := target(reference)
				if !ok {
					diags = append(diags, invalidReference(reference.SourceRange()))
					continue
				}
				if _, ok := r.nodes[target]; !ok {
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Unknown reference",
						Detail:   target + " is not declared.",
						Subject:  reference.SourceRange().Ptr(),
					})
					continue
				}
				diags = append(diags, checkTunnelUse(address, target, reference.SourceRange())...)
				dependencies.Add(address, target)
				used[target] = true
			}
		}
	}
	if diags.HasErrors() {
		return nil, diags
	}
	for name, variable := range r.Variables {
		if used[variable.Address()] && variable.Input == cty.NilVal && variable.Default == cty.NilVal {
			r.Unset = append(r.Unset, name)
		}
	}
	order, err := dependencies.Order()
	if err != nil {
		var cycle *graph.CycleError
		if !errors.As(err, &cycle) {
			panic(err) // Order returns no other error.
		}
		return nil, append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Dependency cycle",
			Detail:   strings.Join(append(cycle.Nodes, cycle.Nodes[0]), " -> ") + ".",
			Subject:  r.nodes[cycle.Nodes[0]].declared.Ptr(),
		})
	}
	return order, nil
}

// outputNode returns the name of the node of an output. No reference can have
// it.
func outputNode(name string) string { return "output " + name }

func (r *resolver) addNodes() hcl.Diagnostics {
	diags := r.addProviders()
	if diags.HasErrors() {
		return diags
	}
	for _, variable := range r.Variables {
		r.nodes[variable.Address()] = node{declared: variable.Range, evaluate: variable.evaluate}
	}
	for _, local := range r.Locals {
		address := local.Address()
		r.nodes[address] = node{
			declared:    local.Range,
			expressions: []hcl.Expression{local.Expr},
			evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
				r.inherited[address] = r.dependencies(known, []hcl.Expression{local.Expr})
				return local.evaluate(known)
			},
		}
	}
	for _, remote := range r.RemoteStates {
		r.nodes[remote.Address()] = node{declared: remote.Range, evaluate: func(scope) (cty.Value, hcl.Diagnostics) { return r.outputsOf(remote) }}
	}
	diags = append(diags, r.addTunnels()...)
	for _, output := range r.Outputs {
		used := append([]hcl.Expression{output.Expr}, output.conditions.expressions()...)
		r.nodes[outputNode(output.Name)] = node{declared: output.Range, expressions: used, evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			dependencies, needs := split(r.dependencies(known, used))
			output.Needs = union(dependencies, needs)
			verdict := r.check(Moment{Address: r.prefix + output.Address()}, output.conditions.before, known)
			value, valueDiags := output.evaluate(known)
			if verdict == passed {
				return value, valueDiags
			}
			// What uses it waits for the condition.
			output.Value = cty.UnknownVal(output.Value.Type())
			if verdict == failed {
				valueDiags = nil
			}
			return cty.UnknownVal(value.Type()), valueDiags
		}}
	}
	for _, address := range slices.Sorted(maps.Keys(r.Data)) {
		diags = append(diags, r.addExternal(address, r.Data[address])...)
	}
	hosts, resources, actions := r.Hosts, r.Resources, r.Actions
	r.Hosts, r.Resources, r.Actions = map[string]*Host{}, map[string]*Resource{}, map[string]*Action{}
	for _, block := range hosts {
		after, afterDiags := linksOf(block.dependsOn, true)
		if diags = append(diags, afterDiags...); afterDiags.HasErrors() {
			continue
		}
		used := expressions(block.Attributes)
		all := used
		if block.maxRemoved != nil {
			all = append(slices.Clone(used), block.maxRemoved)
		}
		r.nodes[block.Address()] = node{
			declared:    block.Range,
			repetition:  block.repetition,
			expressions: all,
			links:       after,
			evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
				if block.maxRemoved != nil {
					limit, diags := evaluateMaxRemoved(known, block.maxRemoved)
					if diags.HasErrors() {
						return cty.DynamicVal, diags
					}
					r.MaxRemoved[block.Name] = limit
				}
				return r.repeat(known, block.repetition, func(one instance, known scope) (cty.Value, hcl.Diagnostics) {
					host := *block
					host.Name += one.suffix
					r.Hosts[host.Name] = &host
					if r.machines != nil {
						if diags := host.moveTo(r.machines); diags.HasErrors() {
							return cty.DynamicVal, diags
						}
					}
					afterDiags := r.comesAfter(known, &host, after)
					r.ofHost[host.Name] = union(r.dependencies(known, used), r.instancesNeed(known, block.repetition), host.After, host.OnMachines)
					r.inherited[block.Address()] = union(r.inherited[block.Address()], r.ofHost[host.Name])
					value, diags := host.evaluate(known)
					return value, append(afterDiags, diags...)
				})
			},
		}
	}
	for _, address := range slices.Sorted(maps.Keys(resources)) {
		block := resources[address]
		if block.Provider != nil {
			diags = append(diags, r.addExternal(address, block)...)
			continue
		}
		diags = append(diags, r.addBlock(address, block, func(resource Resource, _ []string) *Resource {
			added := &resource
			r.Resources[added.Address()] = added
			r.Order = append(r.Order, added.Address())
			r.instances[address] = append(r.instances[address], added.Address())
			return added
		})...)
	}
	for _, address := range slices.Sorted(maps.Keys(actions)) {
		diags = append(diags, r.addBlock(address, &actions[address].Resource, func(resource Resource, after []string) *Resource {
			added := &Action{Resource: resource, Triggers: after}
			r.Actions[added.Address()] = added
			// What comes after it also comes after what it waits for.
			r.instances[address] = append(r.instances[address], added.Address())
			r.members[added.Address()] = union([]string{added.Address()}, added.Dependencies, needed(added.Needs))
			return &added.Resource
		})...)
	}
	for _, name := range slices.Sorted(maps.Keys(r.Modules)) {
		diags = append(diags, r.addModule(r.Modules[name])...)
	}
	return diags
}

// addBlock adds the node of a resource or of an action. The function add adds
// an instance to the configuration, given the resources it is declared after,
// and returns it.
func (r *resolver) addBlock(address string, block *Resource, add func(resource Resource, after []string) *Resource) hcl.Diagnostics {
	host, ok := linkOf(block.Host)
	if !ok || !r.isHost(host) {
		return hcl.Diagnostics{invalidHost(block.Host)}
	}
	after, diags := linksOf(block.DependsOn, !strings.HasPrefix(address, actionRoot+"."))
	if diags.HasErrors() {
		return diags
	}
	used := expressions(block.Attributes)
	for _, expression := range []hcl.Expression{block.privileged, block.rollback, block.createOnly, block.onDelete} {
		if expression != nil {
			used = append(used, expression)
		}
	}
	used = append(used, block.conditions.expressions()...)
	r.nodes[address] = node{
		declared:    block.Range,
		repetition:  block.repetition,
		expressions: used,
		selves:      block.conditions.selves(),
		links:       slices.Concat([]link{host}, after, linksOfTriggers(block.triggers)),
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			return r.repeat(known, block.repetition, func(one instance, known scope) (cty.Value, hcl.Diagnostics) {
				resource := *block
				resource.Module = r.prefix
				resource.Name += one.suffix
				resource.Undetermined = r.undetermined || one.suffix == unknownSuffix
				hostName, diags := r.hostOf(known, host)
				resource.HostName = hostName
				var explicit []string
				for _, l := range after {
					addresses, linkDiags := r.linked(known, l)
					diags = append(diags, linkDiags...)
					explicit = union(explicit, addresses)
				}
				resource.depend(union(explicit, r.dependencies(known, used), r.neededByHost(host, hostName), r.after, r.instancesNeed(known, block.repetition)))
				diags = append(diags, r.setTriggers(known, &resource)...)
				added := add(resource, explicit)
				before := r.check(Moment{Address: added.Address()}, block.conditions.before, known)
				value, valueDiags := added.evaluate(known)
				if before == failed {
					// What the condition protects may not even have a meaning.
					return value, diags
				}
				r.check(Moment{added.Address(), true}, block.conditions.after, known.and(selfRoot, value))
				return value, append(diags, valueDiags...)
			})
		},
	}
	return nil
}

// repeat evaluates each instance of a block.
func (r *resolver) repeat(known scope, times repetition, evaluate func(instance, scope) (cty.Value, hcl.Diagnostics)) (cty.Value, hcl.Diagnostics) {
	instances, diags := times.instances(known)
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	var list []cty.Value
	for _, one := range instances {
		value, valueDiags := evaluate(one, known.with(one.variables))
		one.name(valueDiags)
		diags = append(diags, valueDiags...)
		if valueDiags.HasErrors() {
			// The other instances would have the same errors.
			return cty.DynamicVal, diags
		}
		list = append(list, value)
	}
	return times.value(instances, list), diags
}

// hostOf returns the name of the host that a link names, empty when it is not
// known yet.
func (r *resolver) hostOf(known scope, l link) (string, hcl.Diagnostics) {
	block, _ := target(l.block)
	if variable, ok := strings.CutPrefix(block, "var."); ok {
		return r.hosts[variable], nil
	}
	suffix, diags := r.suffix(known, block, l)
	if diags.HasErrors() || suffix == unknownSuffix {
		return "", diags
	}
	name := strings.TrimPrefix(block, "host.") + suffix
	if _, ok := r.Hosts[name]; ok {
		return name, nil
	}
	if _, ok := r.Hosts[strings.TrimPrefix(block, "host.")+unknownSuffix]; ok {
		return "", nil
	}
	if l.key == nil {
		return "", severalInstances(block, l.rng)
	}
	return "", noInstance(block+suffix, l.rng)
}

// neededByHost returns what a host that a link names depends on. The other instances of its
// block do not count, once its name is known.
func (r *resolver) neededByHost(l link, name string) []string {
	if one, ok := r.ofHost[name]; ok {
		return one
	}
	block, _ := target(l.block)
	return r.inherited[block]
}

// linked returns the addresses of the resources that a link names.
func (r *resolver) linked(known scope, l link) ([]string, hcl.Diagnostics) {
	addresses, diags := r.linkedTo(known, l)
	addresses, _ = split(addresses)
	return addresses, diags
}

func (r *resolver) linkedTo(known scope, l link) ([]string, hcl.Diagnostics) {
	block, _ := target(l.block)
	if l.key == nil {
		return r.resources(r.instances[block]), nil
	}
	suffix, diags := r.suffix(known, block, l)
	if diags.HasErrors() {
		return nil, diags
	}
	if suffix == unknownSuffix || slices.Contains(r.instances[block], r.prefix+block+unknownSuffix) {
		return r.resources(r.instances[block]), nil
	}
	if !slices.Contains(r.instances[block], r.prefix+block+suffix) {
		return nil, noInstance(block+suffix, l.rng)
	}
	return r.resources([]string{r.prefix + block + suffix}), nil
}

// resources returns the resources of instances: themselves, those of a module,
// or an action with those it waits for.
func (r *resolver) resources(instances []string) []string {
	var list []string
	for _, address := range instances {
		if members, ok := r.members[address]; ok {
			list = append(list, members...)
		} else {
			list = append(list, address)
		}
	}
	return list
}

func (r *resolver) suffix(known scope, block string, l link) (string, hcl.Diagnostics) {
	if l.key == nil {
		return "", nil
	}
	key, diags := known.of(l.key)
	if diags.HasErrors() {
		return "", diags
	}
	times := r.nodes[block].repetition
	if times.count == nil && times.forEach == nil {
		return "", hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Invalid reference",
			Detail:   block + " is declared once: it has no key.",
			Subject:  l.rng.Ptr(),
		}}
	}
	return times.suffix(key, l.key)
}

// dependencies returns the resources that expressions use, directly or
// through other declarations.
func (r *resolver) dependencies(known scope, list []hcl.Expression) []string {
	var found []string
	for _, expr := range list {
		for _, use := range uses(expr) {
			all, isResource := r.instances[use.block]
			if !isResource {
				inherited := r.inherited[use.block]
				if name, isHost := strings.CutPrefix(use.block, "host."); isHost && use.key != nil {
					if key, ok := known.keyOf(use.key); ok {
						suffix, diags := r.nodes[use.block].repetition.suffix(key, use.key)
						if one, ok := r.ofHost[name+suffix]; ok && !diags.HasErrors() {
							inherited = one
						}
					}
				}
				found = union(found, inherited)
				continue
			}
			if use.key != nil {
				if key, ok := known.keyOf(use.key); ok {
					suffix, diags := r.nodes[use.block].repetition.suffix(key, use.key)
					if !diags.HasErrors() && slices.Contains(all, r.prefix+use.block+suffix) {
						all = []string{r.prefix + use.block + suffix}
					}
				}
			}
			found = union(found, r.resources(all))
		}
	}
	return found
}

// union returns the sorted elements of the lists, each one once.
func union(lists ...[]string) []string {
	all := slices.Concat(lists...)
	slices.Sort(all)
	return slices.Compact(all)
}

func severalInstances(block string, subject hcl.Range) hcl.Diagnostics {
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Several instances",
		Detail:   fmt.Sprintf("%[1]s is declared several times: choose one with its key, such as %[1]s[each.key].", block),
		Subject:  &subject,
	}}
}

func noInstance(address string, subject hcl.Range) hcl.Diagnostics {
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Unknown reference",
		Detail:   address + " is not declared.",
		Subject:  &subject,
	}}
}

func (v *Variable) evaluate(known scope) (cty.Value, hcl.Diagnostics) {
	value := cty.UnknownVal(v.Type)
	if v.Input != cty.NilVal {
		value = v.Input
	} else if v.Default != cty.NilVal {
		value = v.Default
	}
	if v.Sensitive {
		value = value.Mark(sensitive)
	}
	if !value.IsWhollyKnown() {
		return value, nil
	}
	subject := v.Range
	if v.given != nil {
		subject = *v.given
	}
	known.values = map[string]cty.Value{v.Address(): value}
	var diags hcl.Diagnostics
	for _, one := range v.validations {
		diags = append(diags, known.judge(one, subject, "Invalid value", false)...)
	}
	return value, diags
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
		hostKeyName:  cty.NullVal(cty.List(cty.String)),
		labelsName:   cty.MapValEmpty(cty.String),

		startTimeoutName: cty.NullVal(cty.Number),
	}
	for _, name := range slices.Sorted(maps.Keys(h.Attributes)) {
		expr := h.Attributes[name].Expr
		value, valueDiags := known.of(expr)
		if !valueDiags.HasErrors() {
			if name == hostKeyName {
				value = listed(value)
			}
			value, valueDiags = convertTo(value, attributes[name].Type(), expr)
		}
		if name == labelsName {
			value = orNoLabel(value)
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
	case name == hostKeyName:
		problem = checkHostKey(value)
	case name == labelsName:
		problem = checkHostLabels(value)
	case name == startTimeoutName:
		problem = checkStartTimeout(value)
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
	setting := func(expression hcl.Expression, kind cty.Type, set *cty.Value) {
		if expression == nil {
			return
		}
		value, valueDiags := known.of(expression)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, kind, expression)
		}
		if !valueDiags.HasErrors() {
			value, valueDiags = shown(value, expression)
		}
		diags = append(diags, valueDiags...)
		if !value.IsNull() {
			*set = value
		}
	}
	setting(r.privileged, cty.Bool, &r.Privileged)
	setting(r.rollback, cty.Number, &r.Rollback)
	setting(r.createOnly, cty.Bool, &r.CreateOnly)
	setting(r.onDelete, cty.Bool, &r.OnDelete)
	if !diags.HasErrors() {
		diags = append(diags, r.checkRollback()...)
	}
	return r.Value, diags
}

// checkRollback checks the time after which a change is undone.
func (r *Resource) checkRollback() hcl.Diagnostics {
	if r.Rollback.IsNull() || !r.Rollback.IsKnown() {
		return nil
	}
	problem := ""
	seconds := r.Rollback.AsBigFloat()
	switch {
	case !seconds.IsInt() || seconds.Cmp(big.NewFloat(10)) < 0 || seconds.Cmp(big.NewFloat(600)) > 0:
		problem = "The value is a number of seconds, from 10 to 600."
	case r.Privileged.IsKnown() && r.Privileged.False():
		problem = "What undoes the change runs as root: rollback needs privileged = true."
	default:
		return nil
	}
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Invalid rollback",
		Detail:   problem,
		Subject:  r.rollback.Range().Ptr(),
	}}
}

func isLink(links []link, reference hcl.Traversal) bool {
	return slices.ContainsFunc(links, func(l link) bool { return l.block.SourceRange() == reference.SourceRange() })
}

// linksOf returns the resources, the modules and, where they can be, the
// actions that a list names.
func linksOf(list hcl.Expression, actions bool) (after []link, diags hcl.Diagnostics) {
	if list == nil {
		return nil, nil
	}
	detail := "This is a list of references to resources or modules, such as file.motd or module.web."
	if actions {
		detail = "This is a list of references to resources, modules or actions, such as file.motd, module.web or action.command.reload."
	}
	items, diags := hcl.ExprList(list)
	for _, item := range items {
		l, ok := linkOf(item)
		// What is not a reference has no root.
		root := ""
		if ok {
			root = l.block.RootName()
		}
		if !ok || reserved[root] && root != "module" && (root != actionRoot || !actions) {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid dependency",
				Detail:   detail,
				Subject:  item.Range().Ptr(),
			})
			continue
		}
		after = append(after, l)
	}
	return after, diags
}

// scope is what an expression can use: the values of the declarations, by
// address, and the functions.
type scope struct {
	// local holds each or count, inside the block that has them.
	local     map[string]cty.Value
	values    map[string]cty.Value
	functions map[string]function.Function
}

// with returns the scope inside an instance of a block.
func (s scope) with(local map[string]cty.Value) scope {
	s.local = local
	return s
}

// of evaluates an expression whose references all have a value. The result
// is unknown when the evaluation fails, so that a mistake is reported once.
func (s scope) of(expr hcl.Expression) (cty.Value, hcl.Diagnostics) {
	value, diags := expr.Value(s.context(expr.Variables()))
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	return value, diags
}

// context gives their value to references.
func (s scope) context(references []hcl.Traversal) *hcl.EvalContext {
	roots, data := map[string]map[string]cty.Value{}, map[string]map[string]cty.Value{}
	for _, reference := range references {
		if _, ok := s.local[reference.RootName()]; ok {
			continue
		}
		address, _ := target(reference)
		root, name, _ := strings.Cut(address, ".")
		if root == dataRoot {
			// Its names are in objects by type, under data.
			typeName, name, _ := strings.Cut(name, ".")
			if data[typeName] == nil {
				data[typeName] = map[string]cty.Value{}
			}
			data[typeName][name] = s.values[address]
			continue
		}
		if roots[root] == nil {
			roots[root] = map[string]cty.Value{}
		}
		roots[root][name] = s.values[address]
	}
	context := &hcl.EvalContext{Variables: map[string]cty.Value{}, Functions: s.functions}
	maps.Copy(context.Variables, s.local)
	for root, names := range roots {
		context.Variables[root] = cty.ObjectVal(names)
	}
	if len(data) > 0 {
		types := map[string]cty.Value{}
		for name, sources := range data {
			types[name] = cty.ObjectVal(sources)
		}
		context.Variables[dataRoot] = cty.ObjectVal(types)
	}
	return context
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
	if root := reference.RootName(); root == dataRoot || root == actionRoot {
		if len(reference) < 3 {
			return "", false
		}
		last, ok := reference[2].(hcl.TraverseAttr)
		return root + "." + name.Name + "." + last.Name, ok
	}
	return reference.RootName() + "." + name.Name, true
}

func invalidReference(subject hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Invalid reference",
		Detail:   "A reference is var.NAME, local.NAME, host.NAME, module.NAME, remote_state.NAME, data.TYPE.NAME, for a resource TYPE.NAME or, in a provider block, tunnel.NAME.",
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
