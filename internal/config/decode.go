// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/provider"
)

// Host is a machine the resources are applied to.
type Host struct {
	// Name is the name of the block, with the key of the instance when the
	// block is declared several times.
	Name       string
	Attributes hcl.Attributes
	// Value is an object with every argument, null when it is not set.
	Value cty.Value
	Range hcl.Range
	// After holds the addresses of the objects of providers that the machine comes after,
	// and OnMachines those of the resources of other machines, and of the actions.
	After, OnMachines []string
	// Waits tells that one of them is still to be changed: the machine may be off until then.
	Waits bool

	repetition repetition
	dependsOn  hcl.Expression
	// maxRemoved is the limit of the block, nil without any.
	maxRemoved hcl.Expression
}

// The connections to a host.
const (
	ConnectionSSH   = "ssh"
	ConnectionLocal = "local"
)

// Address is the name of the host in a reference.
func (h *Host) Address() string { return "host." + h.Name }

// Resource is a thing to manage on a host.
type Resource struct {
	// Module is the start of the address of what a module declares, such as
	// module.web. with its final dot. It is empty outside of the modules.
	Module string
	Type   string
	// Name is the name of the block, with the key of the instance when the
	// block is declared several times.
	Name string
	// Host is the expression of the host the resource belongs to.
	Host hcl.Expression
	// DependsOn is the list of the resources to handle before this one, nil
	// when it is not set.
	DependsOn hcl.Expression
	// Privileged is a boolean, true when the resource is managed as root. It
	// is unknown when it depends on a variable without value.
	Privileged cty.Value
	// Rollback is the number of seconds after which a change is undone when the
	// machine can no longer be reached, null when it never is.
	Rollback cty.Value
	// CreateOnly is a boolean, true when an object that exists is left as it is.
	// It is unknown when it depends on a variable without value.
	CreateOnly cty.Value
	// OnDelete is a boolean, true for an action that is also done once one of
	// its triggers is removed.
	OnDelete cty.Value
	// Ignored tells which arguments are only used to create the object, nil for
	// none.
	Ignored *Ignored
	// Rules tell what may happen to its object.
	Rules Rules
	// Held tells that a data source is not read yet: one of its preconditions is not
	// known.
	Held bool
	// ReplaceTriggers tell which other changes replace its object.
	ReplaceTriggers []Trigger
	// Keeps tells which parts of the object of a provider keep their value once it
	// exists, and Secret names its attributes whose kept value is sensitive.
	Keeps  provider.Ignored
	Secret []string
	// HostName and Dependencies are the name of the host and the addresses
	// of the resources this one depends on, directly or through other
	// declarations.
	HostName     string
	Dependencies []string
	// Needs holds the addresses of what it also comes from without waiting for it: the
	// data sources that it uses, and what gives the instances of its block.
	Needs []string
	// Attributes are the arguments specific to the type of the resource.
	Attributes hcl.Attributes
	// Value is an object with the attributes.
	Value cty.Value
	Range hcl.Range
	// Provider is the provider of the resource, nil for a type that tofa has.
	// Declared is then what is declared, and Value the object it gives.
	Provider *Source
	Declared cty.Value
	// Data tells that it is a data source: it is only read. After holds the
	// addresses of what depends_on names, and OnMachines those of the resources of
	// machines and of the actions among them, or that a reference names: their
	// changes may change what is read.
	Data              bool
	After, OnMachines []string
	// Undetermined tells that count or for_each depends on a variable without
	// value: the resource stands for instances that are not known.
	Undetermined bool

	privileged hcl.Expression
	rollback   hcl.Expression
	createOnly hcl.Expression
	onDelete   hcl.Expression
	repetition repetition
	triggers   []trigger
	conditions conditions
	body       hcl.Body
}

// Address is the name of the resource in a reference.
func (r *Resource) Address() string {
	if r.Data {
		return r.Module + dataRoot + "." + r.Type + "." + r.Name
	}
	return r.Module + r.Type + "." + r.Name
}

// Action is an operation done on a host once resources have changed, or on
// demand.
type Action struct {
	Resource
	// Triggers are the addresses of the resources that trigger the action.
	Triggers []string
}

// Address is the name of the action.
func (a *Action) Address() string { return a.Module + actionRoot + "." + a.Type + "." + a.Name }

var rootSchema = &hcl.BodySchema{
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "variable", LabelNames: []string{"name"}},
		{Type: "locals"},
		{Type: "host", LabelNames: []string{"name"}},
		{Type: "resource", LabelNames: []string{"type", "name"}},
		{Type: "action", LabelNames: []string{"type", "name"}},
		{Type: dataRoot, LabelNames: []string{"type", "name"}},
		{Type: "output", LabelNames: []string{"name"}},
		{Type: "module", LabelNames: []string{"name"}},
		{Type: "providers"},
		trustHeader,
		{Type: "provider", LabelNames: []string{"name"}},
		stateHeader,
		remoteStateHeader,
		{Type: tunnelRoot, LabelNames: []string{"name"}},
		{Type: removedRoot},
	},
}

var hostSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "connection"},
		{Name: "address"},
		{Name: "user"},
		{Name: "port"},
		{Name: hostKeyName},
		{Name: labelsName},
		{Name: startTimeoutName},
		{Name: "depends_on"},
	},
	Blocks: []hcl.BlockHeaderSchema{lifecycleHeader},
}

var resourceSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "host", Required: true},
		{Name: "depends_on"},
		{Name: "privileged"},
		{Name: "rollback"},
		{Name: "create_only"},
	},
	Blocks: []hcl.BlockHeaderSchema{lifecycleHeader},
}

var actionSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "host", Required: true},
		{Name: "triggered_by"},
		{Name: "privileged"},
		{Name: "rollback"},
		{Name: "on_delete"},
	},
}

// actionRoot is the type of the blocks of the actions, and the start of the
// references to them: action.TYPE.NAME.
const actionRoot = "action"

// reserved are the first names of the references that are not resources: no
// resource type can have them.
var reserved = map[string]bool{"var": true, "local": true, "host": true, actionRoot: true, "module": true, "each": true, "count": true, "remote_state": true, dataRoot: true, tunnelRoot: true}

// decode adds the blocks of a file to the configuration, whose providers are
// known.
func (c *Config) decode(content *hcl.BodyContent) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, block := range content.Blocks {
		if block.Type == trustHeader.Type {
			// Its label is no name that a reference uses.
			diags = append(diags, decodeTrust(block, c.dir, c.trust)...)
			continue
		}
		if labelDiags := checkLabels(block); labelDiags.HasErrors() {
			diags = append(diags, labelDiags...)
			continue
		}
		// The settings of a provider are its own: they may have such a block.
		if block.Type != "resource" && block.Type != "provider" && block.Type != dataRoot && block.Type != removedRoot && block.Type != "host" {
			if lifecycleDiags := noLifecycle(block); lifecycleDiags.HasErrors() {
				diags = append(diags, lifecycleDiags...)
				continue
			}
		}
		switch block.Type {
		case "variable":
			diags = append(diags, c.decodeVariable(block)...)
		case "locals":
			diags = append(diags, c.decodeLocals(block)...)
		case "host":
			diags = append(diags, c.decodeHost(block)...)
		case "resource":
			diags = append(diags, c.decodeResource(block)...)
		case "action":
			diags = append(diags, c.decodeAction(block)...)
		case dataRoot:
			diags = append(diags, c.decodeData(block)...)
		case "output":
			diags = append(diags, c.decodeOutput(block)...)
		case "module":
			diags = append(diags, c.decodeModule(block)...)
		case "provider":
			diags = append(diags, c.decodeSettings(block)...)
		case "state":
			diags = append(diags, c.decodeState(block)...)
		case "remote_state":
			diags = append(diags, c.decodeRemoteState(block)...)
		case tunnelRoot:
			diags = append(diags, c.decodeTunnel(block)...)
		case removedRoot:
			diags = append(diags, c.decodeRemoved(block)...)
		}
	}
	return diags
}

func (c *Config) decodeHost(block *hcl.Block) hcl.Diagnostics {
	repeated, remain, diags := block.Body.PartialContent(&hcl.BodySchema{Attributes: repetitionSchema})
	content, contentDiags := remain.Content(hostSchema)
	diags = append(diags, contentDiags...)
	times, timesDiags := decodeRepetition(repeated)
	diags = append(diags, timesDiags...)
	maxRemoved, lifecycleDiags := decodeHostLifecycle(content.Blocks, times)
	diags = append(diags, lifecycleDiags...)
	host := &Host{Name: block.Labels[0], Attributes: content.Attributes, Range: block.DefRange, repetition: times, maxRemoved: maxRemoved}
	if attribute, ok := content.Attributes["depends_on"]; ok {
		host.dependsOn = attribute.Expr
		// It has no value.
		delete(host.Attributes, "depends_on")
	}
	if previous, ok := c.Hosts[host.Name]; ok {
		return append(diags, duplicate(host.Address(), host.Range, previous.Range))
	}
	c.Hosts[host.Name] = host
	return diags
}

func (c *Config) decodeResource(block *hcl.Block) hcl.Diagnostics {
	if reserved[block.Labels[0]] {
		return hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Reserved resource type",
			Detail:   fmt.Sprintf("%q starts another kind of reference and cannot be a resource type.", block.Labels[0]),
			Subject:  &block.LabelRanges[0],
		}}
	}
	var resource *Resource
	var diags hcl.Diagnostics
	if source := c.providerOf(block.Labels[0]); source != nil {
		resource, diags = decodeExternal(block, source)
	} else {
		resource, diags = decodeBlock(block, resourceSchema, "depends_on")
	}
	if previous, ok := c.Resources[resource.Address()]; ok {
		return append(diags, duplicate(resource.Address(), resource.Range, previous.Range))
	}
	c.Resources[resource.Address()] = resource
	return diags
}

func (c *Config) decodeAction(block *hcl.Block) hcl.Diagnostics {
	resource, diags := decodeBlock(block, actionSchema, "triggered_by")
	action := &Action{Resource: *resource}
	if previous, ok := c.Actions[action.Address()]; ok {
		return append(diags, duplicate(action.Address(), action.Range, previous.Range))
	}
	c.Actions[action.Address()] = action
	return diags
}

// decodeBlock decodes what resources and actions have in common; after is the
// name of the argument that lists the resources they come after.
func decodeBlock(block *hcl.Block, schema *hcl.BodySchema, after string) (*Resource, hcl.Diagnostics) {
	repeated, remain, diags := block.Body.PartialContent(&hcl.BodySchema{Attributes: repetitionSchema})
	times, timesDiags := decodeRepetition(repeated)
	diags = append(diags, timesDiags...)
	content, remain, contentDiags := remain.PartialContent(schema)
	diags = append(diags, contentDiags...)
	attributes, attributeDiags := remain.JustAttributes()
	diags = append(diags, attributeDiags...)
	settings, settingsDiags := decodeLifecycle(content.Blocks, false)
	diags = append(diags, settingsDiags...)

	resource := &Resource{
		Type:       block.Labels[0],
		Name:       block.Labels[1],
		Attributes: attributes,
		Privileged: cty.False,
		Rollback:   cty.NullVal(cty.Number),
		CreateOnly: cty.False,
		OnDelete:   cty.False,
		Ignored:    settings.ignored,
		Rules:      settings.rules,
		triggers:   settings.triggers,
		conditions: settings.conditions,
		Range:      block.DefRange,
		repetition: times,
	}
	if attribute, ok := content.Attributes["host"]; ok {
		resource.Host = attribute.Expr
	}
	if attribute, ok := content.Attributes[after]; ok {
		resource.DependsOn = attribute.Expr
	}
	if attribute, ok := content.Attributes["privileged"]; ok {
		resource.privileged = attribute.Expr
	}
	if attribute, ok := content.Attributes["rollback"]; ok {
		resource.rollback = attribute.Expr
	}
	if attribute, ok := content.Attributes["create_only"]; ok {
		resource.createOnly = attribute.Expr
	}
	if attribute, ok := content.Attributes["on_delete"]; ok {
		resource.onDelete = attribute.Expr
	}
	return resource, diags
}

// checkLabels checks that the labels of a block can be used in a reference.
func checkLabels(block *hcl.Block) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for i, label := range block.Labels {
		if hclsyntax.ValidIdentifier(label) {
			continue
		}
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid name",
			Detail:   fmt.Sprintf("%q must start with a letter and hold only letters, digits, underscores and dashes.", label),
			Subject:  &block.LabelRanges[i],
		})
	}
	return diags
}

func duplicate(address string, subject, previous hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Duplicate declaration",
		Detail:   fmt.Sprintf("%s is already declared at %s.", address, previous),
		Subject:  &subject,
	}
}
