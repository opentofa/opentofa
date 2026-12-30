// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"encoding/json"
	"io"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
)

// signature describes a function. The names are those of tofu metadata functions
// -json.
type signature struct {
	Description string          `json:"description,omitempty"`
	ReturnType  json.RawMessage `json:"return_type"`
	Parameters  []parameter     `json:"parameters,omitempty"`
	Variadic    *parameter      `json:"variadic_parameter,omitempty"`
}

type parameter struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Nullable    bool            `json:"is_nullable,omitempty"`
	Type        json.RawMessage `json:"type"`
}

// showFunctions writes the functions that the expressions can call, as JSON. The
// option -json, which tofu needs, changes nothing.
func showFunctions(args []string, stdout, stderr io.Writer) int {
	flags := newFlags("metadata functions")
	flags.Bool("json", false)
	if code, ok := parseArguments(flags, args, 0, 0, "", stderr); !ok {
		return code
	}
	signatures := map[string]signature{}
	for name, one := range config.Functions() {
		signatures[name] = signatureOf(one)
	}
	return printJSON(stdout, stderr, struct {
		jsonHeader
		Functions map[string]signature `json:"function_signatures"`
	}{newJSONHeader(), signatures})
}

func signatureOf(one function.Function) signature {
	described := signature{Description: one.Description()}
	arguments := make([]cty.Type, len(one.Params()))
	for i, declared := range one.Params() {
		arguments[i] = declared.Type
		described.Parameters = append(described.Parameters, parameterOf(declared))
	}
	if declared := one.VarParam(); declared != nil {
		last := parameterOf(*declared)
		described.Variadic = &last
	}
	given, err := one.ReturnType(arguments)
	if err != nil {
		// It depends on the values.
		given = cty.DynamicPseudoType
	}
	described.ReturnType = typeText(given)
	return described
}

func parameterOf(declared function.Parameter) parameter {
	return parameter{Name: declared.Name, Description: declared.Description, Nullable: declared.AllowNull, Type: typeText(declared.Type)}
}

// typeText returns a type as JSON. The one of an expression that is not evaluated has
// no name: it is any type.
func typeText(ty cty.Type) json.RawMessage {
	text, err := ctyjson.MarshalType(ty)
	if err != nil {
		return json.RawMessage(`"dynamic"`)
	}
	return text
}
