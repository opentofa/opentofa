// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// Evaluate computes an expression with the values of a configuration that was loaded,
// as a local value would. The name is the one of its text in the diagnostics. What is
// sensitive is marked in the result.
func (c *Config) Evaluate(name, text string) (cty.Value, hcl.Diagnostics) {
	c.Files[name] = &hcl.File{Bytes: []byte(text)}
	expr, diags := hclsyntax.ParseExpression([]byte(text), name, hcl.InitialPos)
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	for _, reference := range expr.Variables() {
		address, ok := target(reference)
		_, declared := c.resolver.nodes[address]
		switch {
		case !ok:
			diags = append(diags, invalidReference(reference.SourceRange()))
		case reference.RootName() == actionRoot:
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid reference",
				Detail:   "An action has no value.",
				Subject:  reference.SourceRange().Ptr(),
			})
		case !declared:
			diags = append(diags, noInstance(address, reference.SourceRange())...)
		}
	}
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	value, diags := c.resolver.known.of(expr)
	return value, c.withoutSecrets(diags)
}

// Unclosed tells that an expression goes on after its last line: a bracket or a text
// is still open.
func Unclosed(text string) bool {
	tokens, _ := hclsyntax.LexExpression([]byte(text), "", hcl.InitialPos)
	open := 0
	for _, token := range tokens {
		switch token.Type {
		case hclsyntax.TokenOParen, hclsyntax.TokenOBrace, hclsyntax.TokenOBrack, hclsyntax.TokenOHeredoc, hclsyntax.TokenTemplateInterp, hclsyntax.TokenTemplateControl:
			open++
		case hclsyntax.TokenCParen, hclsyntax.TokenCBrace, hclsyntax.TokenCBrack, hclsyntax.TokenCHeredoc, hclsyntax.TokenTemplateSeqEnd:
			open--
		}
	}
	return open > 0
}
