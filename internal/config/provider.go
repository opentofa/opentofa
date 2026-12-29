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
)

// Source is where a provider comes from. The types of its resources start with
// its name.
type Source struct {
	Name string
	// Program is the path of the provider.
	Program string
	Range   hcl.Range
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
}

// settings is the block that configures a provider.
type settings struct {
	body hcl.Body
	rng  hcl.Range
}

// providerNode returns the name of the node of the configuration of a provider.
// No reference can have it.
func providerNode(name string) string { return "provider " + name }

var sourceSchema = map[string]cty.Type{"source": cty.String}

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
		path, pathDiags := sourcePath(attribute.Expr)
		diags = append(diags, pathDiags...)
		c.Providers[name] = &Source{Name: name, Program: absolute(filepath.Join(c.dir, path)), Range: attribute.NameRange}
	}
	return diags
}

// sourcePath reads the description of a provider, before anything has a value.
func sourcePath(expr hcl.Expression) (string, hcl.Diagnostics) {
	value, diags := expr.Value(nil)
	if diags.HasErrors() {
		return "", diags
	}
	if !value.Type().IsObjectType() || value.IsNull() {
		return "", invalid(expr, `A provider is described by an object, such as { source = "./terraform-provider-random" }.`)
	}
	for name := range value.Type().AttributeTypes() {
		if _, ok := sourceSchema[name]; !ok {
			return "", invalid(expr, fmt.Sprintf("A provider has no argument %q. Its argument is: source.", name))
		}
	}
	if !value.Type().HasAttribute("source") {
		return "", invalid(expr, "A provider needs a source.")
	}
	source := value.GetAttr("source")
	if source.Type() != cty.String || source.IsNull() || !strings.HasPrefix(source.AsString(), "./") && !strings.HasPrefix(source.AsString(), "../") {
		return "", invalid(expr, "The source of a provider is the path of its program, which starts with ./ or ../ and from the directory of this file.")
	}
	return source.AsString(), nil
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
	content, remain, contentDiags := remain.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "depends_on"}}})
	diags = append(diags, contentDiags...)
	resource := &Resource{
		Type:       block.Labels[0],
		Name:       block.Labels[1],
		Provider:   source,
		Privileged: cty.False,
		Rollback:   cty.NullVal(cty.Number),
		CreateOnly: cty.False,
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
			if absolute(previous.Program) != absolute(source.Program) {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError, Summary: "Two providers with one name",
					Detail:  fmt.Sprintf("The provider %q has another source at %s.", name, previous.Range),
					Subject: source.Range.Ptr(),
				})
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
		spec := running.Config.Spec()
		r.nodes[providerNode(name)] = node{
			declared:   given.rng,
			references: dynblock.VariablesHCLDec(given.body, spec),
			evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
				r.inherited[providerNode(name)] = r.dependenciesOf(dynblock.VariablesHCLDec(given.body, spec))
				value, diags := known.body(given.body, spec)
				if !diags.HasErrors() {
					diags = append(diags, r.engine.Configure(source, value)...)
				}
				return cty.DynamicVal, at(diags, given.rng)
			},
		}
	}
	return diags
}

// addExternal adds the node of a resource of a provider.
func (r *resolver) addExternal(address string, block *Resource) hcl.Diagnostics {
	after, diags := linksOf(block.DependsOn)
	if diags.HasErrors() {
		return diags
	}
	running, diags := r.start(block.Provider)
	if diags.HasErrors() {
		return diags
	}
	schema, ok := running.Resources[block.Type]
	if !ok {
		return hcl.Diagnostics{{
			Severity: hcl.DiagError, Summary: "Unknown resource type",
			Detail:  fmt.Sprintf("The provider %q has no resource type %q. Its types are: %s.", block.Provider.Name, block.Type, strings.Join(slices.Sorted(maps.Keys(running.Resources)), ", ")),
			Subject: block.Range.Ptr(),
		}}
	}
	spec := schema.Spec()
	references := dynblock.VariablesHCLDec(block.body, spec)
	r.nodes[address] = node{
		declared:   block.Range,
		repetition: block.repetition,
		references: references,
		links:      after,
		after:      []string{providerNode(block.Provider.Name)},
		evaluate: func(known scope) (cty.Value, hcl.Diagnostics) {
			return r.repeat(known, block.repetition, func(one instance, known scope) (cty.Value, hcl.Diagnostics) {
				resource := *block
				resource.Module = r.prefix
				resource.Name += one.suffix
				resource.Undetermined = r.undetermined || one.suffix == unknownSuffix
				resource.Dependencies = union(r.dependenciesOf(references), r.inherited[providerNode(block.Provider.Name)], r.after)
				var diags hcl.Diagnostics
				for _, l := range after {
					addresses, linkDiags := r.linked(known, l)
					diags = append(diags, linkDiags...)
					resource.Dependencies = union(resource.Dependencies, addresses)
				}
				declared, bodyDiags := known.body(block.body, spec)
				if diags = append(diags, bodyDiags...); diags.HasErrors() {
					return cty.DynamicVal, at(diags, block.Range)
				}
				resource.Declared = declared
				r.Resources[resource.Address()] = &resource
				r.Order = append(r.Order, resource.Address())
				r.instances[address] = append(r.instances[address], resource.Address())
				value, valueDiags := r.engine.Value(&resource)
				if diags = append(diags, valueDiags...); diags.HasErrors() {
					return cty.DynamicVal, at(diags, block.Range)
				}
				// What is sensitive in the declaration still is in the result.
				_, marks := declared.UnmarkDeepWithPaths()
				resource.Value = schema.Mark(value.MarkWithPaths(marks), sensitive)
				return resource.Value, diags
			})
		},
	}
	return nil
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
	dir := filepath.Join(from.dir, block.Source)
	if seen[absolute(dir)] {
		return nil
	}
	seen[absolute(dir)] = true
	// Its errors are reported when it is called.
	module, _ := read(from.parser, dir)
	names := slices.Collect(maps.Keys(module.Providers))
	for _, inner := range module.Modules {
		names = append(names, usedProviders(module, inner, seen)...)
	}
	return names
}
