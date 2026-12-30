// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package config reads the configuration written in HCL.
package config

import (
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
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
	// MaxRemoved holds how many of their hosts the blocks may lose at once, by name of
	// block. Those that do not tell it are not there.
	MaxRemoved map[string]MaxRemoved
	// Modules holds the calls of modules by name.
	Modules map[string]*Module
	// Providers holds the providers by name.
	Providers map[string]*Source
	// Resources holds the resources by address, those of the modules included.
	Resources map[string]*Resource
	// Data holds the data sources by address, without those of the modules.
	Data map[string]*Resource
	// Actions holds the actions by address, those of the modules included.
	Actions map[string]*Action
	// RemoteStates holds the states of other configurations by name.
	RemoteStates map[string]*RemoteState
	// Tunnels holds the tunnels by name.
	Tunnels map[string]*Tunnel
	// Outputs holds the outputs by name.
	Outputs map[string]*Output
	// Order holds the addresses of the resources, each one after those it
	// depends on.
	Order []string

	// Engine runs the providers, nil when there is none.
	Engine Engine
	// Unset holds the names of the variables that are used and have no value.
	Unset []string

	inputs   map[string]string
	values   map[string]Given
	dir      string
	parser   *reader
	settings map[string]settings
	trust    map[string]trust
	// removed holds the rules of the removed blocks by address.
	removed map[string]BlockRule
	// Conditions tell what the conditions gave, those of the modules included.
	Conditions *Conditions
	// state is where the state block is, nil when there is none.
	state *hcl.Range
	// resolver is the one that evaluated the configuration.
	resolver *resolver
	// machines are those of the hosts of a test, by name, nil when it is not one that
	// is applied. again then evaluates it again.
	machines map[string]Machine
	again    func() (*Config, hcl.Diagnostics)
}

// Load reads the configuration files of a directory, without its
// subdirectories. The configuration is never nil: its files give the source
// of the diagnostics. The inputs give the variables, by name, a value that
// replaces their default. The engine runs the providers; it may be nil when
// there is none.
func Load(dir string, inputs map[string]string, engine Engine) (*Config, hcl.Diagnostics) {
	return LoadWith(dir, inputs, nil, engine)
}

// LoadWith is Load with values that have their type too. A variable is in the inputs or in
// the values, not in both.
func LoadWith(dir string, inputs map[string]string, values map[string]Given, engine Engine) (*Config, hcl.Diagnostics) {
	return evaluate(newReader(), dir, inputs, maps.Clone(values), engine)
}

// Given is a value given to a variable, and where it comes from.
type Given struct {
	Value cty.Value
	Range hcl.Range
	// isFromFile tells that it comes from a file of values, which may have more of them than
	// the configuration has variables.
	isFromFile bool
}

// Load reads the configuration of a unit like the function Load. Its variables get
// values instead of texts. A sensitive value needs a sensitive variable. The outputs are
// those of the units that it depends on, by the name of the unit.
func (s *Stack) Load(unit *Unit, values map[string]Given, outputs map[string]map[string]RemoteOutput, engine Engine) (*Config, hcl.Diagnostics) {
	files := newReader()
	files.trusted, files.units = trustedBy(s.trust), outputs
	return evaluate(files, unit.Dir, nil, values, engine)
}

func evaluate(files *reader, dir string, inputs map[string]string, values map[string]Given, engine Engine) (config *Config, diags hcl.Diagnostics) {
	config, diags = read(files, dir)
	defer func() { diags = config.withoutSecrets(diags) }()
	config.inputs, config.values, config.Engine = inputs, values, engine
	if diags.HasErrors() {
		return config, diags
	}
	files.begin(dir, config.trust)
	for _, variable := range config.Variables {
		if variable.host {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid type",
				Detail:   "Only the caller of a module gives a host to a variable. Here, declare a host block.",
				Subject:  variable.Range.Ptr(),
			})
		}
	}
	diags = append(diags, config.setInputs(inputs)...)
	diags = append(diags, config.setValues()...)
	if diags.HasErrors() {
		return config, diags
	}
	if diags = append(diags, config.resolve(engine)...); diags.HasErrors() {
		// They may tell why.
		diags = append(config.Failed(), diags...)
	}
	return config, diags
}

// read reads the blocks of the files of a directory. Their references are not
// resolved. The parser holds the files that were already read.
func read(parser *reader, dir string) (config *Config, diags hcl.Diagnostics) {
	defer func() { diags = config.withoutSecrets(diags) }()
	config = &Config{
		dir:        dir,
		parser:     parser,
		Files:      parser.Files(),
		Modules:    map[string]*Module{},
		Variables:  map[string]*Variable{},
		Locals:     map[string]*Local{},
		Hosts:      map[string]*Host{},
		MaxRemoved: map[string]MaxRemoved{},
		Resources:  map[string]*Resource{},
		Data:       map[string]*Resource{},
		Actions:    map[string]*Action{},
		Outputs:    map[string]*Output{},
		Providers:  map[string]*Source{},
		settings:   map[string]settings{},
		trust:      map[string]trust{},
		removed:    map[string]BlockRule{},

		RemoteStates: map[string]*RemoteState{},
		Tunnels:      map[string]*Tunnel{},
	}

	paths, diags := parser.list(dir)
	for _, path := range paths {
		_, fileDiags := parser.ParseHCLFile(path)
		diags = append(diags, fileDiags...)
	}
	if diags.HasErrors() {
		return config, diags
	}
	// The providers tell which types of resources are theirs.
	contents := make([]*hcl.BodyContent, len(paths))
	for i, path := range paths {
		var contentDiags hcl.Diagnostics
		contents[i], contentDiags = config.Files[path].Body.Content(rootSchema)
		diags = append(diags, contentDiags...)
		for _, block := range contents[i].Blocks.OfType("providers") {
			diags = append(diags, config.decodeProviders(block)...)
		}
	}
	for _, content := range contents {
		diags = append(diags, config.decode(content)...)
	}
	return config, append(diags, config.checkSettings()...)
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
		if !entry.IsDir() && isConfiguration(name) {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	if len(paths) == 0 {
		return nil, noFile(dir)
	}
	return paths, nil
}

func isConfiguration(name string) bool {
	return !strings.HasPrefix(name, ".") && filepath.Ext(name) == Extension
}

func noFile(dir string) hcl.Diagnostics {
	return hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "No configuration file",
		Detail:   "The directory " + dir + " has no " + Extension + " file.",
	}}
}
