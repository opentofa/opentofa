// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

// Schema describes the arguments and the values of a type of resource, or the
// configuration of a provider.
type Schema struct {
	Block
	// Version grows when the form of the saved values changes.
	Version int64
}

// Block is a list of attributes and of blocks inside it.
type Block struct {
	Attributes map[string]*Attribute
	Blocks     map[string]*NestedBlock
	Text
}

// Text is what a provider tells to whoever reads its schema.
type Text struct {
	Description string
	// Markdown tells that the description is written in Markdown.
	Markdown   bool
	Deprecated bool
}

// Attribute is a value of a block. It is declared, computed by the provider,
// or computed when it is not declared.
type Attribute struct {
	Type                         cty.Type
	Required, Optional, Computed bool
	// Sensitive tells that the value must not be shown.
	Sensitive bool
	// Nested describes the objects of the value when each of their attributes has
	// its own description, nil otherwise. They are written as values, not as
	// blocks.
	Nested *NestedBlock
	Text
}

// Nesting tells how many times a block is declared inside another one, and
// what its value is.
type Nesting int

// The nestings.
const (
	// Single is a block declared at most once, an object.
	Single Nesting = iota
	// Group is a block declared at most once, an object that is never null.
	Group
	// List is a list of objects.
	List
	// Set is a set of objects.
	Set
	// Map is a map of objects, whose key is the label of the block.
	Map
)

// NestedBlock is a block inside another one.
type NestedBlock struct {
	Block
	Nesting Nesting
	// Min and Max are how many times it is declared; no limit when Max is 0.
	Min, Max int64
}

// Type is the type of the value of a block.
func (b *Block) Type() cty.Type {
	attributes := map[string]cty.Type{}
	for name, attribute := range b.Attributes {
		attributes[name] = attribute.Type
	}
	for name, nested := range b.Blocks {
		attributes[name] = nested.valueType()
	}
	return cty.Object(attributes)
}

// valueType is the type of all the blocks with a name.
func (n *NestedBlock) valueType() cty.Type {
	object := n.Type()
	switch {
	case n.Nesting == Set:
		return cty.Set(object)
	case n.Nesting != List && n.Nesting != Map:
		return object
	case object.HasDynamicTypes():
		// The elements may have different types.
		return cty.DynamicPseudoType
	case n.Nesting == List:
		return cty.List(object)
	}
	return cty.Map(object)
}

// attribute is what the two versions of the protocol tell of an attribute.
type attribute interface {
	GetName() string
	GetType() []byte
	GetRequired() bool
	GetOptional() bool
	GetComputed() bool
	GetSensitive() bool
	GetDescription() string
	GetDeprecated() bool
}

func readAttribute(from attribute, markdown bool, nested *NestedBlock) (*Attribute, error) {
	one := &Attribute{Text: Text{from.GetDescription(), markdown, from.GetDeprecated()}, Nested: nested, Required: from.GetRequired(), Optional: from.GetOptional(), Computed: from.GetComputed(), Sensitive: from.GetSensitive()}
	if nested != nil {
		one.Type = nested.valueType()
		return one, nil
	}
	var err error
	if one.Type, err = ctyjson.UnmarshalType(from.GetType()); err != nil {
		return nil, fmt.Errorf("the type of %s: %w", from.GetName(), err)
	}
	return one, nil
}

// readSchemas reads what a provider tells of itself.
func readSchemas[S any](read func(S) (*Schema, error), problems []*tfplugin5.Diagnostic, provider S, resources, data map[string]S) (*Schema, map[string]*Schema, map[string]*Schema, hcl.Diagnostics, error) {
	diags := diagnostics(problems)
	if diags.HasErrors() {
		return nil, nil, nil, diags, nil
	}
	config, err := read(provider)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("the schema of the provider: %w", err)
	}
	all := func(from map[string]S) map[string]*Schema {
		list := map[string]*Schema{}
		for name, one := range from {
			schema, readErr := read(one)
			if readErr != nil {
				err = fmt.Errorf("the schema of %s: %w", name, readErr)
			}
			list[name] = schema
		}
		return list
	}
	resourceSchemas, dataSchemas := all(resources), all(data)
	return config, resourceSchemas, dataSchemas, diags, err
}

func readSchema5(from *tfplugin5.Schema) (*Schema, error) {
	block, err := readBlock5(from.GetBlock())
	if err != nil {
		return nil, err
	}
	return &Schema{Block: *block, Version: from.GetVersion()}, nil
}

func readBlock5(from *tfplugin5.Schema_Block) (*Block, error) {
	block := newBlock()
	block.Text = Text{from.GetDescription(), from.GetDescriptionKind() == tfplugin5.StringKind_MARKDOWN, from.GetDeprecated()}
	for _, one := range from.GetAttributes() {
		var err error
		if block.Attributes[one.Name], err = readAttribute(one, one.DescriptionKind == tfplugin5.StringKind_MARKDOWN, nil); err != nil {
			return nil, err
		}
	}
	for _, nested := range from.GetBlockTypes() {
		inside, err := readBlock5(nested.Block)
		if err != nil {
			return nil, fmt.Errorf("the block %s: %w", nested.TypeName, err)
		}
		if err := block.add(nested.TypeName, inside, nested.Nesting.String(), nested.MinItems, nested.MaxItems); err != nil {
			return nil, err
		}
	}
	return block, nil
}

func readSchema6(from *tfplugin6.Schema) (*Schema, error) {
	block, err := readBlock6(from.GetBlock())
	if err != nil {
		return nil, err
	}
	return &Schema{Block: *block, Version: from.GetVersion()}, nil
}

func readBlock6(from *tfplugin6.Schema_Block) (*Block, error) {
	block := newBlock()
	block.Text = Text{from.GetDescription(), from.GetDescriptionKind() == tfplugin6.StringKind_MARKDOWN, from.GetDeprecated()}
	if err := block.addAttributes6(from.GetAttributes()); err != nil {
		return nil, err
	}
	for _, nested := range from.GetBlockTypes() {
		inside, err := readBlock6(nested.Block)
		if err != nil {
			return nil, fmt.Errorf("the block %s: %w", nested.TypeName, err)
		}
		if err := block.add(nested.TypeName, inside, nested.Nesting.String(), nested.MinItems, nested.MaxItems); err != nil {
			return nil, err
		}
	}
	return block, nil
}

func (b *Block) addAttributes6(from []*tfplugin6.Schema_Attribute) error {
	for _, one := range from {
		var nested *NestedBlock
		if one.NestedType != nil {
			nesting, ok := nestings[one.NestedType.Nesting.String()]
			if !ok {
				return fmt.Errorf("the attribute %s has an unknown nesting, %s", one.Name, one.NestedType.Nesting)
			}
			nested = &NestedBlock{Block: *newBlock(), Nesting: nesting}
			if err := nested.addAttributes6(one.NestedType.Attributes); err != nil {
				return fmt.Errorf("the attribute %s: %w", one.Name, err)
			}
		}
		var err error
		if b.Attributes[one.Name], err = readAttribute(one, one.DescriptionKind == tfplugin6.StringKind_MARKDOWN, nested); err != nil {
			return err
		}
	}
	return nil
}

func newBlock() *Block {
	return &Block{Attributes: map[string]*Attribute{}, Blocks: map[string]*NestedBlock{}}
}

// nestings holds the nestings by the name that the protocol gives them.
var nestings = map[string]Nesting{"SINGLE": Single, "GROUP": Group, "LIST": List, "SET": Set, "MAP": Map}

func (b *Block) add(name string, inside *Block, nesting string, least, most int64) error {
	known, ok := nestings[nesting]
	if !ok {
		return fmt.Errorf("the block %s has an unknown nesting, %s", name, nesting)
	}
	b.Blocks[name] = &NestedBlock{Block: *inside, Nesting: known, Min: least, Max: most}
	return nil
}
