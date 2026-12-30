// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

const (
	// ValuesExtension ends the names of the files that give values to the variables.
	ValuesExtension = ".tfvars"
	// valuesFile is the one that is read without being named, before those that end with
	// automatic.
	valuesFile = "tofa" + ValuesExtension
	automatic  = ".auto" + ValuesExtension
	// asJSON ends the names of those that are in JSON.
	asJSON = ".json"
)

// ReadValues reads a file that gives values to the variables, in HCL or, when its name ends
// with .json, in JSON. The diagnostics have no source: a value may be a secret.
func ReadValues(path string) (map[string]Given, hcl.Diagnostics) {
	parser := hclparse.NewParser()
	parse := parser.ParseHCLFile
	if strings.HasSuffix(path, asJSON) {
		parse = parser.ParseJSONFile
	}
	file, diags := parse(path)
	if diags.HasErrors() {
		return nil, diags
	}
	attributes, diags := file.Body.JustAttributes()
	if diags.HasErrors() {
		return nil, diags
	}
	values := map[string]Given{}
	for _, name := range slices.Sorted(maps.Keys(attributes)) {
		value, valueDiags := attributes[name].Expr.Value(nil)
		diags = append(diags, valueDiags...)
		values[name] = Given{Value: value, Range: attributes[name].Range, isFromFile: true}
	}
	return values, diags
}

// AutomaticValues reads the files of values of a directory that no option names. Each one
// replaces the values of the former ones: tofa.tfvars, tofa.tfvars.json, then those that end
// with .auto.tfvars or .auto.tfvars.json, by name.
func AutomaticValues(dir string) (map[string]Given, hcl.Diagnostics) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		// Reading the configuration tells it.
		return nil, nil
	}
	paths := []string{valuesFile, valuesFile + asJSON}
	for _, entry := range entries {
		if name := entry.Name(); strings.HasSuffix(strings.TrimSuffix(name, asJSON), automatic) && name[0] != '.' {
			paths = append(paths, name)
		}
	}
	values := map[string]Given{}
	var diags hcl.Diagnostics
	for _, name := range paths {
		if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == name && !entry.IsDir() }) {
			continue
		}
		found, fileDiags := ReadValues(filepath.Join(dir, name))
		diags = append(diags, fileDiags...)
		maps.Copy(values, found)
	}
	return values, diags
}

// Missing returns the variables of the configuration of a directory that need a value and
// have none, in the order of their names. What cannot be read is left to Load.
func Missing(dir string, inputs map[string]string, values map[string]Given) []*Variable {
	configuration, diags := read(newReader(), dir)
	if diags.HasErrors() {
		return nil
	}
	var missing []*Variable
	for _, name := range slices.Sorted(maps.Keys(configuration.Variables)) {
		variable := configuration.Variables[name]
		_, hasInput := inputs[name]
		_, hasValue := values[name]
		_, hasEnvironment := os.LookupEnv(environmentPrefix + name)
		if variable.Default == cty.NilVal && !variable.host && !hasInput && !hasValue && !hasEnvironment {
			missing = append(missing, variable)
		}
	}
	return missing
}
