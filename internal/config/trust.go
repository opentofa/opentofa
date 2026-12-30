// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"path/filepath"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	modules "github.com/opentofa/opentofa/internal/module"
)

var trustHeader = hcl.BlockHeaderSchema{Type: "trust", LabelNames: []string{"repository"}}

// trust tells which keys sign the modules of some repositories.
type trust struct {
	modules.Trust
	declared hcl.Range
}

func trustedBy(declared map[string]trust) []modules.Trust {
	var trusted []modules.Trust
	for _, one := range declared {
		trusted = append(trusted, one.Trust)
	}
	return trusted
}

// decodeTrust reads which keys are trusted for some repositories, before anything
// has a value. Their files are read when a module needs them.
func decodeTrust(block *hcl.Block, dir string, known map[string]trust) hcl.Diagnostics {
	content, diags := block.Body.Content(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "keys", Required: true}}})
	name, err := modules.ParseName(block.Labels[0])
	if err != nil {
		return append(diags, &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Invalid name", Detail: sentence(err), Subject: &block.LabelRanges[0]})
	}
	if previous, ok := known[name]; ok {
		return append(diags, duplicate("The trust in "+name, block.DefRange, previous.declared))
	}
	declared := trust{modules.Trust{Name: name, From: block.DefRange.String()}, block.DefRange}
	known[name] = declared
	attribute, ok := content.Attributes["keys"]
	if !ok {
		return diags
	}
	list, listDiags := hcl.ExprList(attribute.Expr)
	if diags = append(diags, listDiags...); listDiags.HasErrors() {
		return diags
	}
	const form = "The keys are a list of files, whose paths start with ./ or ../ and from the directory of this file."
	if len(list) == 0 {
		return append(diags, invalid(attribute.Expr, form)...)
	}
	for _, one := range list {
		value, valueDiags := one.Value(nil)
		if diags = append(diags, valueDiags...); valueDiags.HasErrors() {
			continue
		}
		if value.Type() != cty.String || value.IsNull() || !modules.IsLocal(value.AsString()) {
			diags = append(diags, invalid(one, form)...)
			continue
		}
		declared.Files = append(declared.Files, filepath.Join(dir, value.AsString()))
	}
	known[name] = declared
	return diags
}
