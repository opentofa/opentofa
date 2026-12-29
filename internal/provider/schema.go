// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"fmt"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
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
}

// Attribute is a value of a block. It is declared, computed by the provider,
// or computed when it is not declared.
type Attribute struct {
	Type                         cty.Type
	Required, Optional, Computed bool
	// Sensitive tells that the value must not be shown.
	Sensitive bool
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
		object := nested.Type()
		switch nested.Nesting {
		case List, Map:
			switch {
			case object.HasDynamicTypes():
				// The elements may have different types.
				attributes[name] = cty.DynamicPseudoType
			case nested.Nesting == List:
				attributes[name] = cty.List(object)
			default:
				attributes[name] = cty.Map(object)
			}
		case Set:
			attributes[name] = cty.Set(object)
		default:
			attributes[name] = object
		}
	}
	return cty.Object(attributes)
}

func readSchema(from *tfplugin5.Schema) (*Schema, error) {
	if from == nil {
		return &Schema{}, nil
	}
	block, err := readBlock(from.Block)
	if err != nil {
		return nil, err
	}
	return &Schema{Block: *block, Version: from.Version}, nil
}

func readBlock(from *tfplugin5.Schema_Block) (*Block, error) {
	block := &Block{Attributes: map[string]*Attribute{}, Blocks: map[string]*NestedBlock{}}
	for _, attribute := range from.GetAttributes() {
		ty, err := ctyjson.UnmarshalType(attribute.Type)
		if err != nil {
			return nil, fmt.Errorf("the type of %s: %w", attribute.Name, err)
		}
		block.Attributes[attribute.Name] = &Attribute{
			Type: ty, Required: attribute.Required, Optional: attribute.Optional, Computed: attribute.Computed, Sensitive: attribute.Sensitive,
		}
	}
	nestings := map[tfplugin5.Schema_NestedBlock_NestingMode]Nesting{
		tfplugin5.Schema_NestedBlock_SINGLE: Single,
		tfplugin5.Schema_NestedBlock_GROUP:  Group,
		tfplugin5.Schema_NestedBlock_LIST:   List,
		tfplugin5.Schema_NestedBlock_SET:    Set,
		tfplugin5.Schema_NestedBlock_MAP:    Map,
	}
	for _, nested := range from.GetBlockTypes() {
		nesting, ok := nestings[nested.Nesting]
		if !ok {
			return nil, fmt.Errorf("the block %s has an unknown nesting, %s", nested.TypeName, nested.Nesting)
		}
		inside, err := readBlock(nested.Block)
		if err != nil {
			return nil, fmt.Errorf("the block %s: %w", nested.TypeName, err)
		}
		block.Blocks[nested.TypeName] = &NestedBlock{Block: *inside, Nesting: nesting, Min: nested.MinItems, Max: nested.MaxItems}
	}
	return block, nil
}
