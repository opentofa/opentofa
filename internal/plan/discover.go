// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Sought is what to look for on a machine.
type Sought struct {
	// Host is the name of a declared host.
	Host     string
	Packages []string
	// Privileged reads as root, and declares that root manages what is found.
	Privileged bool
}

// Discovery holds the declarations of what a machine already has.
type Discovery struct {
	sought       Sought
	declarations []*declaration
	// skipped tells what is not declared, and why; managed, what already is.
	skipped, managed []string
	// used tells whether the configuration or its state has an address, or the
	// start of one.
	used func(address string) bool
}

// declaration is a resource to declare.
type declaration struct {
	typeName string
	key      string
	// name is the one of the block, once all the declarations are known.
	name string
	// arguments holds those that are texts, and settings those that are not.
	arguments map[string]string
	settings  []string
	comments  []string
	// parent is what it comes after, nil for none, or the address of what is
	// already declared.
	parent  *declaration
	managed string
	// content is the one of a file. Secret tells why it is hidden, and then
	// lineEnd whether it ends with a line break.
	content string
	secret  string
	lineEnd bool
}

// Discover looks for what some packages have on a machine, without changing
// anything there or in the state. What the configuration declares, or what the
// state has, is left out.
func Discover(configuration *config.Config, store *state.Store, connect Connect, sought Sought) (_ *Discovery, diags hcl.Diagnostics) {
	declared := configuration.Hosts[sought.Host]
	if declared == nil {
		detail := fmt.Errorf("host.%s is not a host of the configuration", printable(sought.Host))
		if len(configuration.Hosts) > 0 {
			detail = fmt.Errorf("%w. Its hosts are: %s", detail, names(configuration.Hosts))
		}
		return nil, hcl.Diagnostics{failure("Unknown host", detail, nil)}
	}
	host, known := reach(declared)
	if !known {
		return nil, hcl.Diagnostics{failure("Unknown value", fmt.Errorf("how to reach host.%s depends on a value that is not known. Give it, with -var for a variable", sought.Host), declared.Range.Ptr())}
	}
	list, diags := targets(configuration)
	if diags.HasErrors() {
		return nil, diags
	}
	recorded, err := savedState(configuration, store)
	if err != nil {
		return nil, append(diags, failure("Cannot read the state", err, nil))
	}

	machines := newMachines(connect)
	machines.trust.learn(configuration, recorded)
	defer func() {
		if err := machines.close(); err != nil && !diags.HasErrors() {
			diags = append(diags, failure("Cannot leave the machine", err, declared.Range.Ptr()))
		}
	}()
	machine, err := machines.get(host)
	if err != nil {
		return nil, append(diags, failure("Unreachable host", err, declared.Range.Ptr()))
	}
	e := &explorer{
		found:    &Discovery{sought: sought, used: usedAddresses(configuration, recorded)},
		managed:  managedBy(configuration, list, recorded, host.Endpoint()),
		declares: func(address string) bool { return configuration.Resources[address] != nil },
		seen:     map[string]bool{},
		at: func(typeName string) place {
			return place{host: host, machine: machine, typeName: typeName, privileged: sought.Privileged}
		},
	}
	packages := slices.Clone(sought.Packages)
	slices.Sort(packages)
	for _, name := range slices.Compact(packages) {
		if err := e.explore(name); err != nil {
			return nil, append(diags, failure("Cannot discover the package "+printable(name), errors.New(printable(err.Error())), nil))
		}
	}
	return e.found, diags
}

// usedAddresses returns a function that finds the start of an address in a
// configuration and in its state.
func usedAddresses(configuration *config.Config, recorded *state.State) func(string) bool {
	used := map[string]bool{}
	add := func(address string) {
		// Without the key of an instance, nor what is inside a module.
		parts := strings.SplitN(address, ".", 3)
		if len(parts) > 1 {
			name, _, _ := strings.Cut(parts[1], "[")
			used[parts[0]+"."+name] = true
		}
	}
	for address := range configuration.Resources {
		add(address)
	}
	for address := range recorded.Resources {
		add(address)
	}
	for name := range configuration.Variables {
		add("var." + name)
	}
	for name := range configuration.Modules {
		add("module." + name)
	}
	return func(address string) bool { return used[address] }
}

// managedBy returns the addresses of what is managed on a machine, by claim. Two
// types can manage the same path.
func managedBy(configuration *config.Config, declared []target, recorded *state.State, endpoint string) map[string]string {
	managed := map[string]string{}
	for address, one := range recorded.Resources {
		if lastHost(configuration, one).Endpoint() != endpoint {
			continue
		}
		if kind, ok := resource.Lookup(one.Type); ok {
			managed[claimOf(one.Type, kind.Key(), one.Attributes[kind.Key()])] = address
		}
	}
	for _, t := range declared {
		if t.reachable && t.key != "" && t.host.Endpoint() == endpoint {
			managed[claimOf(t.declared.Type, t.kind.Key(), t.key)] = t.declared.Address()
		}
	}
	return managed
}

// claimOf identifies an object on its machine.
func claimOf(typeName, keyName, key string) string {
	if keyName == "path" {
		typeName = keyName
	}
	if typeName == "service" {
		key = strings.TrimSuffix(key, ".service")
	}
	return claim("", typeName, key)
}

// explorer turns what the agent finds into declarations.
type explorer struct {
	found *Discovery
	// managed holds the addresses of what is already managed.
	managed map[string]string
	// declares tells whether the configuration declares an address.
	declares func(address string) bool
	seen     map[string]bool
	at       func(typeName string) place
	// silent tells that the services cannot be read.
	silent bool
}

func (e *explorer) explore(name string) error {
	if problem := (resource.Package{}).Arguments()["name"].Check(name); problem != "" {
		return errors.New(problem)
	}
	object, err := e.at("package").do(agent.Request{Operation: agent.Survey, Key: name})
	if err != nil {
		return err
	}
	survey, err := agent.ReadSurvey(object)
	if err != nil {
		return err
	}
	if survey == nil {
		return fmt.Errorf("it is not installed on host.%s", e.found.sought.Host)
	}
	parent := &declaration{typeName: "package", key: name, arguments: map[string]string{"name": name}}
	comment := "Version " + survey.Version
	if len(survey.Parts) > 0 {
		comment += ", with " + strings.Join(survey.Parts, ", ")
	}
	parent.comments = []string{comment + "."}
	if address, ok := e.managed[claimOf("package", "name", name)]; ok && e.declares(address) {
		parent.managed = address
	}
	e.add(parent)

	directories := map[string]*declaration{}
	for _, one := range survey.Found {
		if one.Problem != "" {
			e.skip(one.Path, one.Problem)
			continue
		}
		after := parent
		if directory := directories[filepath.Dir(one.Path)]; directory != nil {
			after = directory
		}
		if added := e.file(one, after); added != nil && one.Type == "directory" {
			directories[one.Path] = added
		}
	}
	if survey.Truncated {
		e.skip("the rest of "+name, "there are too many files")
	}
	for _, unit := range survey.Units {
		e.service(unit, parent)
	}
	return nil
}

// add keeps a declaration, unless its object is already managed or there is
// something wrong with it. It tells whether it did.
func (e *explorer) add(d *declaration) bool {
	kind, ok := resource.Lookup(d.typeName)
	if !ok {
		return false
	}
	id := claimOf(d.typeName, kind.Key(), d.key)
	if e.seen[id] {
		return false
	}
	e.seen[id] = true
	if address, ok := e.managed[id]; ok {
		e.found.managed = append(e.found.managed, printable(d.key)+": "+address)
		return false
	}
	arguments := kind.Arguments()
	for _, name := range slices.Sorted(maps.Keys(d.arguments)) {
		value := d.arguments[name]
		argument, known := arguments[name]
		switch {
		case !known:
			delete(d.arguments, name)
		case !sameInHCL(value):
			e.skip(d.key, "its "+name+" cannot be written in HCL")
			return false
		case argument.Check == nil || argument.Check(value) == "":
		case name == "owner" || name == "group":
			d.comments = append(d.comments, fmt.Sprintf("Its %s is %s, which has no usable name.", name, value))
			delete(d.arguments, name)
		default:
			e.skip(d.key, "its "+name+" cannot be declared: "+value)
			return false
		}
	}
	e.found.declarations = append(e.found.declarations, d)
	return true
}

func (e *explorer) skip(what, why string) {
	line := printable(what) + ": " + printable(why)
	if why == resource.Unreadable && !e.found.sought.Privileged {
		line += " (-privileged reads as root)"
	}
	if !slices.Contains(e.found.skipped, line) {
		e.found.skipped = append(e.found.skipped, line)
	}
}

// file adds a file, a directory or a link, and returns it.
func (e *explorer) file(one resource.Found, parent *declaration) *declaration {
	d := &declaration{typeName: one.Type, key: one.Path, arguments: maps.Clone(one.Attributes), parent: parent, secret: one.Secret, lineEnd: one.LineEnd}
	if e.managed[claimOf(one.Type, "path", one.Path)] == "" {
		switch one.Type {
		case "file":
			if d.secret == "" && !e.read(d) {
				return nil
			}
		case "directory", "symlink":
		default:
			return nil
		}
	}
	for name, usual := range map[string]string{"owner": "root", "group": "root"} {
		if d.arguments[name] == usual {
			delete(d.arguments, name)
		}
	}
	mode := map[string]string{"file": "0644", "directory": "0755"}[one.Type]
	// Without a mode, only its owner can read a file that is sensitive.
	if d.arguments["mode"] == mode && d.secret == "" {
		delete(d.arguments, "mode")
	}
	if !e.add(d) {
		return nil
	}
	return d
}

// read gives its content to the declaration of a file. The file may have changed
// since the survey.
func (e *explorer) read(d *declaration) bool {
	object, err := e.at("file").read(d.key, nil)
	switch {
	case err != nil:
		e.skip(d.key, resource.Unreadable)
		return false
	case object == nil || !maps.Equal(object.Attributes, d.arguments):
		e.skip(d.key, "it changed while it was read")
		return false
	}
	d.content = string(object.Content)
	if d.secret = resource.LooksSecret(d.key, object.Content); d.secret != "" {
		d.content = ""
	} else if !sameInHCL(d.content) {
		e.skip(d.key, "its text cannot be written in HCL")
		return false
	}
	return true
}

// service adds a unit of systemd, if it runs or starts with the machine.
func (e *explorer) service(unit string, parent *declaration) {
	if e.silent {
		return
	}
	name := strings.TrimSuffix(unit, ".service")
	object, err := e.at("service").read(name, nil)
	if err != nil {
		e.silent = true
		e.skip("the services", err.Error())
		return
	}
	if object == nil {
		return
	}
	running, enabled := object.Attributes["running"] == "true", object.Attributes["enabled"] == "true"
	d := &declaration{typeName: "service", key: name, arguments: map[string]string{"name": name}, parent: parent}
	switch {
	case !running && !enabled:
		return
	case !running:
		d.comments = []string{"It does not run now."}
	case !enabled:
		d.comments = []string{"It does not start with the machine."}
	}
	// What is not true may be on purpose, or not: it is left as it is.
	if running {
		d.settings = append(d.settings, "running")
	}
	if enabled {
		d.settings = append(d.settings, "enabled")
	}
	e.add(d)
}

// sameInHCL tells whether a text is the same once HCL has read it: it changes
// the way some letters are encoded.
func sameInHCL(text string) bool {
	return utf8.ValidString(text) && cty.StringVal(text).AsString() == text
}

// Empty tells whether there is nothing to declare.
func (d *Discovery) Empty() bool { return len(d.declarations) == 0 }

// Warnings returns what the user must know: what is hidden, what is not declared,
// and what was already managed.
func (d *Discovery) Warnings() []string {
	var list []string
	for _, one := range d.declarations {
		if one.secret != "" {
			list = append(list, "Hidden, give its value: "+printable(one.key)+": "+one.secret)
		}
	}
	for _, line := range d.skipped {
		list = append(list, "Not declared: "+line)
	}
	for _, line := range d.managed {
		list = append(list, "Already managed: "+line)
	}
	return list
}
