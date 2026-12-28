// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package config reads the configuration written in HCL.
package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

// Extension is the extension of the configuration files.
const Extension = ".hcl"

// Config is the configuration held by the files of a directory.
type Config struct {
	// Files holds the parsed files by path, to show the source of a
	// diagnostic.
	Files map[string]*hcl.File
	// Variables and Locals hold the variables and the local values by name.
	Variables map[string]*Variable
	Locals    map[string]*Local
	// Hosts holds the hosts by name.
	Hosts map[string]*Host
	// Resources holds the resources by address.
	Resources map[string]*Resource
	// Actions holds the actions by address.
	Actions map[string]*Action
	// Outputs holds the outputs by name.
	Outputs map[string]*Output
	// Order holds the addresses of the resources, each one after those it
	// depends on.
	Order []string

	dir string
}

// Load reads the configuration files of a directory, without its
// subdirectories. The configuration is never nil: its files give the source
// of the diagnostics. The inputs give the variables, by name, a value that
// replaces their default.
func Load(dir string, inputs map[string]string) (*Config, hcl.Diagnostics) {
	parser := hclparse.NewParser()
	config := &Config{
		dir:       dir,
		Variables: map[string]*Variable{},
		Locals:    map[string]*Local{},
		Hosts:     map[string]*Host{},
		Resources: map[string]*Resource{},
		Actions:   map[string]*Action{},
		Outputs:   map[string]*Output{},
	}

	paths, diags := list(dir)
	for _, path := range paths {
		_, fileDiags := parser.ParseHCLFile(path)
		diags = append(diags, fileDiags...)
	}
	config.Files = parser.Files()
	if diags.HasErrors() {
		return config, diags
	}
	for _, path := range paths {
		diags = append(diags, config.decode(config.Files[path].Body)...)
	}
	if diags.HasErrors() {
		return config, diags
	}
	diags = append(diags, config.setInputs(inputs)...)
	if diags.HasErrors() {
		return config, diags
	}
	diags = append(diags, config.resolve()...)
	return config, diags
}

// list returns the paths of the configuration files of a directory, sorted.
// Hidden files, such as the lock files of other tools, are left out.
func list(dir string) ([]string, hcl.Diagnostics) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Cannot read the configuration directory",
			Detail:   err.Error() + ".",
		}}
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || filepath.Ext(name) != Extension {
			continue
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	if len(paths) == 0 {
		return nil, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "No configuration file",
			Detail:   "The directory " + dir + " has no " + Extension + " file.",
		}}
	}
	return paths, nil
}
