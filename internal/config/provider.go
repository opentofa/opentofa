// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/dynblock"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// Source is where a provider comes from. The types of its resources start with
// its name.
type Source struct {
	Name string
	// Program is the path of the provider, empty when it is published, and Declared
	// the one that the file gives, whose links are not followed.
	Program, Declared string
	// Published is the address of a published provider, nil for a program, and
	// Constraint tells which of its versions fit.
	Published  *registry.Address
	Constraint registry.Constraint
	Range      hcl.Range
	// Tunnels holds the names of the tunnels that its configuration uses.
	Tunnels []string
	// RunOn is the machine that the provider runs on, nil for this computer. It is
	// set before the engine gets the configuration of the provider.
	RunOn *RunOn
	// Needs holds the addresses of the resources and of the data sources that its
	// configuration comes from.
	Needs []string

	// written is the source as it is in the file.
	written string
}

// ID identifies the provider among all the sources.
func (s *Source) ID() string {
	if s.Published != nil {
		return s.Published.String()
	}
	return absolute(s.Program)
}

// Engine runs the providers of a configuration and knows their objects.
type Engine interface {
	// Provider returns a provider, which it starts the first time.
	Provider(source *Source) (*provider.Provider, error)
	// Configure gives its configuration to a provider.
	Configure(source *Source, value cty.Value) hcl.Diagnostics
	// Value returns the value of the object of a resource, given the declared
	// one. What is not known yet is unknown.
	Value(resource *Resource) (cty.Value, hcl.Diagnostics)
	// Data returns the value of a data source, given the declared one.
	Data(source *Resource) (cty.Value, hcl.Diagnostics)
	// Awaits tells whether what a host comes after is still to be made.
	Awaits(host *Host) bool
	// Judges tells whether the conditions count: not when the objects are given as
	// they were last.
	Judges() bool
}

// settings is the block that configures a provider.
type settings struct {
	body hcl.Body
	rng  hcl.Range
}

// providerNode returns the name of the node of the configuration of a provider.
// No reference can have it.
func providerNode(name string) string { return "provider " + name }

// sourceArguments are what describes a provider.
var sourceArguments = []string{"source", "version"}

// decodeProviders reads a block that lists the providers.
func (c *Config) decodeProviders(block *hcl.Block) hcl.Diagnostics {
	attributes, diags := block.Body.JustAttributes()
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		attribute := attributes[name]
		if strings.Contains(name, "_") {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError, Summary: "Invalid name", Detail: "The name of a provider has no underscore: it ends at the first one of the types of its resources.", Subject: attribute.NameRange.Ptr(),
			})
			continue
		}
		if previous, ok := c.Providers[name]; ok {
			diags = append(diags, duplicate("The provider "+name, attribute.NameRange, previous.Range))
			continue
		}
		source, sourceDiags := readSource(attribute.Expr)
		diags = append(diags, sourceDiags...)
		source.Name, source.Range = name, attribute.NameRange
		if source.Published != nil {
			// A repository of GitHub may have another name than its provider.
			address, err := source.Published.Named(name)
			if err != nil {
				diags = append(diags, invalid(attribute.Expr, ended(err))...)
			}
			source.Published = &address
		}
		if source.Published == nil {
			if _, remote := c.parser.rootOf(c.dir); remote {
				diags = append(diags, invalid(attribute.Expr, "A remote module only uses published providers: it does not choose a program of this computer.")...)
			}
			source.Declared = filepath.Join(c.dir, source.written)
			source.Program = absolute(source.Declared)
		}
		c.Providers[name] = source
	}
	return diags
}

// readSource reads the description of a provider, before anything has a value.
// The source is never nil.
func readSource(expr hcl.Expression) (*Source, hcl.Diagnostics) {
	source := &Source{}
	value, diags := expr.Value(nil)
	if diags.HasErrors() {
		return source, diags
	}
	if !value.Type().IsObjectType() || value.IsNull() {
		return source, invalid(expr, `A provider is described by an object, such as { source = "hashicorp/random", version = "3.7.2" }.`)
	}
	texts := map[string]string{}
	for name := range value.Type().AttributeTypes() {
		if !slices.Contains(sourceArguments, name) {
			return source, invalid(expr, fmt.Sprintf("A provider has no argument %q. Its arguments are: %s.", name, strings.Join(sourceArguments, ", ")))
		}
		one := value.GetAttr(name)
		if one.Type() != cty.String || one.IsNull() {
			return source, invalid(expr, fmt.Sprintf("The %s of a provider is a text.", name))
		}
		texts[name] = one.AsString()
	}
	written, ok := texts["source"]
	if !ok {
		return source, invalid(expr, "A provider needs a source.")
	}
	source.written = written
	version, hasVersion := texts["version"]
	if strings.HasPrefix(written, "./") || strings.HasPrefix(written, "../") {
		if hasVersion {
			return source, invalid(expr, "A program of this computer has no version to choose: only a published provider has one.")
		}
		return source, nil
	}
	address, err := registry.ParseAddress(written)
	if err != nil {
		return source, invalid(expr, fmt.Sprintf("The source of a provider is the path of a program, which starts with ./ or ../ and from the directory of this file, or the address of a published provider: %s.", err))
	}
	source.Published = &address
	if hasVersion {
		if source.Constraint, err = registry.ParseConstraint(version); err != nil {
			return source, invalid(expr, err.Error()+".")
		}
	}
	return source, nil
}

func (c *Config) decodeSettings(block *hcl.Block) hcl.Diagnostics {
	name := block.Labels[0]
	if previous, ok := c.settings[name]; ok {
		return hcl.Diagnostics{duplicate("The configuration of the provider "+name, block.DefRange, previous.rng)}
	}
	c.settings[name] = settings{body: block.Body, rng: block.DefRange}
	return nil
}

// checkSettings checks that each configured provider is declared.
func (c *Config) checkSettings() hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(c.settings)) {
		if _, ok := c.Providers[name]; !ok {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError, Summary: "Unknown provider", Detail: fmt.Sprintf("The provider %q is not in a providers block.", name), Subject: c.settings[name].rng.Ptr(),
			})
		}
	}
	return diags
}

// providerOf returns the provider that a type of resource belongs to, nil when
// tofa has the type.
func (c *Config) providerOf(typeName string) *Source {
	name, _, _ := strings.Cut(typeName, "_")
	return c.Providers[name]
}

// decodeExternal decodes a resource of a provider. Its arguments are read once
// the provider tells what they are.
func decodeExternal(block *hcl.Block, source *Source) (*Resource, hcl.Diagnostics) {
	repeated, remain, diags := block.Body.PartialContent(&hcl.BodySchema{Attributes: repetitionSchema})
	times, timesDiags := decodeRepetition(repeated)
	diags = append(diags, timesDiags...)
	content, remain, contentDiags := remain.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "depends_on"}}, Blocks: []hcl.BlockHeaderSchema{lifecycleHeader}})
	diags = append(diags, contentDiags...)
	settings, settingsDiags := decodeLifecycle(content.Blocks, block.Type == dataRoot)
	diags = append(diags, settingsDiags...)
	resource := &Resource{
		Type:       block.Labels[0],
		Name:       block.Labels[1],
		Provider:   source,
		Privileged: cty.False,
		Rollback:   cty.NullVal(cty.Number),
		CreateOnly: cty.False,
		Ignored:    settings.ignored,
		Rules:      settings.rules,
		triggers:   settings.triggers,
		conditions: settings.conditions,
		Range:      block.DefRange,
		repetition: times,
		body:       remain,
	}
	if attribute, ok := content.Attributes["depends_on"]; ok {
		resource.DependsOn = attribute.Expr
	}
	return resource, diags
}

// start returns a provider that runs.
func (r *resolver) start(source *Source) (*provider.Provider, hcl.Diagnostics) {
	if r.engine == nil {
		panic("a configuration with providers needs an engine")
	}
	running, err := r.engine.Provider(source)
	if err != nil {
		return nil, hcl.Diagnostics{{
			Severity: hcl.DiagError, Summary: "Cannot start a provider", Detail: fmt.Sprintf("The provider %q: %s", source.Name, err), Subject: source.Range.Ptr(),
		}}
	}
	return running, nil
}

// addProviders adds the nodes of the configurations of the providers.
func (r *resolver) addProviders() hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, name := range slices.Sorted(maps.Keys(r.Providers)) {
		source := r.Providers[name]
		if previous, ok := r.sources[name]; ok {
			if previous.ID() != source.ID() {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError, Summary: "Two providers with one name",
					Detail:  fmt.Sprintf("The provider %q has another source at %s.", name, previous.Range),
					Subject: source.Range.Ptr(),
				})
			}
			if source.Published != nil && previous.ID() == source.ID() {
				// The one that runs must fit this module too.
				_, startDiags := r.start(source)
				diags = append(diags, startDiags...)
			}
			// The caller of the module configures it.
			continue
		}
		r.sources[name] = source
		running, startDiags := r.start(source)
		if diags = append(diags, startDiags...); startDiags.HasErrors() {
			continue
		}
		given, ok := r.settings[name]
		if !ok {
			given = settings{body: hcl.EmptyBody(), rng: source.Range}
		}
		place, body, placeDiags := r.placementOf(given, running.Config)
		if diags = append(diags, placeDiags...); placeDiags.HasErrors() {
			continue
		}
		spec := running.Config.Spec()
		references := dynblock.VariablesHCLDec(body, spec)
		source.Tunnels = tunnelsOf(references)
		if place != nil && len(source.Tunnels) > 0 {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError, Summary: "Tunnel for a provider on a machine",
				Detail:  fmt.Sprintf("A tunnel starts on this computer, and the provider %q runs on a machine: give it the address as this machine sees it.", name),
				Subject: given.rng.Ptr(),
			})
			continue
		}
		r.nodes[providerNode(name)] = node{
			declared:    given.rng,
			expressions: place.expressions(),
			links:       place.links(),
			references:  references,
			evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
				on, before, diags := r.place(known, place)
				source.RunOn = on
				r.inherited[providerNode(name)] = union(r.dependenciesOf(references), before)
				dependencies, needs := split(r.inherited[providerNode(name)])
				source.Needs = union(dependencies, needs)
				value, valueDiags := known.body(body, spec)
				if diags = append(diags, valueDiags...); !diags.HasErrors() {
					diags = append(diags, r.engine.Configure(source, value)...)
				}
				return cty.DynamicVal, at(diags, given.rng)
			},
		}
	}
	return diags
}

// addExternal adds the node of a resource, or of a data source, of a provider.
func (r *resolver) addExternal(address string, block *Resource) hcl.Diagnostics {
	after, diags := linksOf(block.DependsOn, true)
	if diags.HasErrors() {
		return diags
	}
	running, diags := r.start(block.Provider)
	if diags.HasErrors() {
		return diags
	}
	schema, diags := schemaOf(running, block)
	if diags.HasErrors() {
		return diags
	}
	keeps, ignoredDiags := keptParts(block, schema)
	if ignoredDiags.HasErrors() {
		return ignoredDiags
	}
	diags = append(diags, ignoredDiags...)
	spec := schema.Spec()
	references := dynblock.VariablesHCLDec(block.body, spec)
	r.nodes[address] = node{
		declared:    block.Range,
		repetition:  block.repetition,
		references:  references,
		expressions: block.conditions.expressions(),
		selves:      block.conditions.selves(),
		links:       append(after, linksOfTriggers(block.triggers)...),
		after:       []string{providerNode(block.Provider.Name)},
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			return r.repeat(known, block.repetition, func(one instance, known scope) (cty.Value, hcl.Diagnostics) {
				resource := *block
				resource.Module = r.prefix
				resource.Keeps = keeps
				resource.Name += one.suffix
				resource.Undetermined = r.undetermined || one.suffix == unknownSuffix
				resource.depend(union(r.dependenciesOf(references), r.dependencies(known, block.conditions.expressions()), r.inherited[providerNode(block.Provider.Name)], r.after, r.instancesNeed(known, block.repetition)))
				resource.After, _ = split(r.after)
				var diags hcl.Diagnostics
				for _, l := range after {
					addresses, linkDiags := r.linked(known, l)
					diags = append(diags, linkDiags...)
					resource.Dependencies = union(resource.Dependencies, addresses)
					resource.After = union(resource.After, addresses)
				}
				diags = append(diags, r.setTriggers(known, &resource)...)
				if resource.Data {
					r.data = append(r.data, resource.Address())
				}
				before := r.check(Moment{Address: resource.Address()}, block.conditions.before, known)
				if before == failed {
					// What the condition protects may not even have a meaning.
					if resource.Data {
						r.inherited[address] = union(r.inherited[address], resource.gives())
					} else {
						r.addObject(address, &resource)
					}
					return cty.DynamicVal, diags
				}
				resource.Held = before == waiting
				declared, bodyDiags := known.body(block.body, spec)
				if diags = append(diags, bodyDiags...); diags.HasErrors() {
					return cty.DynamicVal, at(diags, block.Range)
				}
				resource.Declared = declared
				var value cty.Value
				var valueDiags hcl.Diagnostics
				if resource.Data {
					// What uses it comes after what it depends on.
					r.inherited[address] = union(r.inherited[address], resource.gives())
					resource.OnMachines = union(r.notExternal(resource.After), r.onMachines(references))
					value, valueDiags = r.engine.Data(&resource)
				} else {
					r.addObject(address, &resource)
					value, valueDiags = r.engine.Value(&resource)
				}
				if diags = append(diags, valueDiags...); diags.HasErrors() {
					return cty.DynamicVal, at(diags, block.Range)
				}
				// What is sensitive in the declaration still is in the result.
				_, marks := declared.UnmarkDeepWithPaths()
				value = value.MarkWithPaths(marks)
				for _, name := range resource.Secret {
					value = value.MarkWithPaths([]cty.PathValueMarks{{Path: cty.GetAttrPath(name), Marks: cty.NewValueMarks(sensitive)}})
				}
				resource.Value = schema.Mark(value, sensitive)
				after := r.check(Moment{resource.Address(), true}, block.conditions.after, known.and(selfRoot, resource.Value))
				if resource.Data && after != passed {
					return cty.UnknownVal(resource.Value.Type()), diags
				}
				return resource.Value, diags
			})
		},
	}
	return diags
}

// at gives a position to the diagnostics that have none.
func at(diags hcl.Diagnostics, subject hcl.Range) hcl.Diagnostics {
	for _, diagnostic := range diags {
		if diagnostic.Subject == nil || diagnostic.Subject.Filename == "" {
			diagnostic.Subject = subject.Ptr()
		}
	}
	return diags
}

// addObject adds an instance of a resource of a provider to the configuration.
func (r *resolver) addObject(block string, resource *Resource) {
	address := resource.Address()
	r.Resources[address] = resource
	r.external[address] = true
	r.Order = append(r.Order, address)
	r.instances[block] = append(r.instances[block], address)
}

// dependenciesOf returns the resources that references name, directly or
// through other declarations.
func (r *resolver) dependenciesOf(references []hcl.Traversal) []string {
	var found []string
	for _, reference := range references {
		block, _ := target(reference)
		if all, ok := r.instances[block]; ok {
			found = union(found, r.resources(all))
		} else {
			found = union(found, r.inherited[block])
		}
	}
	return found
}

// body reads a block whose references all have a value.
func (s scope) body(body hcl.Body, spec hcldec.Spec) (cty.Value, hcl.Diagnostics) {
	context := s.context(dynblock.VariablesHCLDec(body, spec))
	return hcldec.Decode(dynblock.Expand(body, context), spec, context)
}

// providerNodes returns the nodes of the providers that a module uses, with
// those of the modules it calls.
func (r *resolver) providerNodes(block *Module) []string {
	var nodes []string
	for _, name := range usedProviders(r.Config, block, map[string]bool{}) {
		nodes = append(nodes, providerNode(name))
	}
	return nodes
}

func usedProviders(from *Config, block *Module, seen map[string]bool) []string {
	// Its errors are reported when it is called.
	dir, diags := from.parser.enter(from.dir, block)
	if diags.HasErrors() || seen[absolute(dir)] {
		return nil
	}
	seen[absolute(dir)] = true
	module, _ := read(from.parser, dir)
	names := slices.Collect(maps.Keys(module.Providers))
	for _, inner := range module.Modules {
		names = append(names, usedProviders(module, inner, seen)...)
	}
	return names
}
