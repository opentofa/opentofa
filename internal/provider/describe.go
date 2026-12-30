// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"encoding/json"

	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// Description is what a provider manages, as JSON. The names are those of tofu
// providers schema -json.
type Description struct {
	Provider  *schemaDescription            `json:"provider"`
	Resources map[string]*schemaDescription `json:"resource_schemas,omitempty"`
	Data      map[string]*schemaDescription `json:"data_source_schemas,omitempty"`
}

type schemaDescription struct {
	Version int64             `json:"version"`
	Block   *blockDescription `json:"block"`
}

type textDescription struct {
	Description string `json:"description,omitempty"`
	Kind        string `json:"description_kind"`
	Deprecated  bool   `json:"deprecated,omitempty"`
}

type blockDescription struct {
	Attributes map[string]*attributeDescription `json:"attributes,omitempty"`
	Blocks     map[string]*nestedDescription    `json:"block_types,omitempty"`
	textDescription
}

type attributeDescription struct {
	Type   json.RawMessage    `json:"type,omitempty"`
	Nested *nestedDescription `json:"nested_type,omitempty"`
	textDescription
	Required  bool `json:"required,omitempty"`
	Optional  bool `json:"optional,omitempty"`
	Computed  bool `json:"computed,omitempty"`
	Sensitive bool `json:"sensitive,omitempty"`
}

// nestedDescription has a block, or attributes when it is the type of an attribute.
type nestedDescription struct {
	Attributes map[string]*attributeDescription `json:"attributes,omitempty"`
	Block      *blockDescription                `json:"block,omitempty"`
	Nesting    string                           `json:"nesting_mode"`
	Min        int64                            `json:"min_items,omitempty"`
	Max        int64                            `json:"max_items,omitempty"`
}

var nestingNames = map[Nesting]string{Single: "single", Group: "group", List: "list", Set: "set", Map: "map"}

// Describe returns what the provider manages.
func (p *Provider) Describe() (*Description, error) {
	d := &describer{}
	described := &Description{Provider: d.schema(p.Config), Resources: map[string]*schemaDescription{}, Data: map[string]*schemaDescription{}}
	for name, one := range p.Resources {
		described.Resources[name] = d.schema(one)
	}
	for name, one := range p.Data {
		described.Data[name] = d.schema(one)
	}
	return described, d.err
}

// describer keeps the first error, as a type that cannot be written is rare.
type describer struct{ err error }

func (d *describer) schema(from *Schema) *schemaDescription {
	return &schemaDescription{Version: from.Version, Block: d.block(&from.Block)}
}

func (d *describer) block(from *Block) *blockDescription {
	described := &blockDescription{Attributes: d.attributes(from), Blocks: map[string]*nestedDescription{}, textDescription: from.describe()}
	for name, one := range from.Blocks {
		described.Blocks[name] = &nestedDescription{Block: d.block(&one.Block), Nesting: nestingNames[one.Nesting], Min: one.Min, Max: one.Max}
	}
	return described
}

func (d *describer) attributes(from *Block) map[string]*attributeDescription {
	all := map[string]*attributeDescription{}
	for name, one := range from.Attributes {
		described := &attributeDescription{textDescription: one.describe(), Required: one.Required, Optional: one.Optional, Computed: one.Computed, Sensitive: one.Sensitive}
		if one.Nested != nil {
			described.Nested = &nestedDescription{Attributes: d.attributes(&one.Nested.Block), Nesting: nestingNames[one.Nested.Nesting]}
		} else {
			text, err := ctyjson.MarshalType(one.Type)
			if err != nil && d.err == nil {
				d.err = err
			}
			described.Type = text
		}
		all[name] = described
	}
	return all
}

func (t Text) describe() textDescription {
	kind := "plain"
	if t.Markdown {
		kind = "markdown"
	}
	return textDescription{Description: t.Description, Kind: kind, Deprecated: t.Deprecated}
}
