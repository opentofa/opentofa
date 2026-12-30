// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	modules "github.com/opentofa/opentofa/internal/module"
)

// Modules opens the remote modules, whose files must be checked.
type Modules interface {
	Open(source *modules.Source, trusted []modules.Trust) (*modules.Tree, error)
}

// reader reads each file and each directory once: a configuration that is
// evaluated again is still the one that was read first.
type reader struct {
	*hclparse.Parser
	mutex sync.Mutex
	lists map[string][]string
	texts map[string]string
	// saved is where the files come from, nil for the disk.
	saved *Snapshot
	// units holds the outputs of the units that the configuration can read, by the name
	// of the unit.
	units map[string]map[string]RemoteOutput
	// modules opens the remote modules, given the keys that are trusted. trees
	// holds their files by name, such as github.com/org/modules@v1.2.3, which the
	// paths of these files start with. entered holds these names by what the
	// sources ask for.
	modules Modules
	trusted []modules.Trust
	trees   map[string]*modules.Tree
	entered map[string]string
	began   bool
}

func newReader() *reader {
	return &reader{Parser: hclparse.NewParser(), lists: map[string][]string{}, texts: map[string]string{}, trees: map[string]*modules.Tree{}, entered: map[string]string{}}
}

// begin tells which configuration calls all the modules, and which keys it trusts,
// after those of its stack.
func (r *reader) begin(dir string, declared map[string]trust) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.modules == nil {
		r.modules = modules.NewInstalled(dir)
	}
	if !r.began {
		r.trusted = append(r.trusted, trustedBy(declared)...)
		r.began = true
	}
}

// rootOf returns the name of the files of the remote module that has a directory.
func (r *reader) rootOf(dir string) (string, bool) {
	for _, root := range r.entered {
		if within(root, dir) {
			return root, true
		}
	}
	return "", false
}

func within(root, path string) bool {
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// enter returns the directory of the module that a directory calls. The files of a
// remote one must be there.
func (r *reader) enter(from string, block *Module) (string, hcl.Diagnostics) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	refused := func(err error) hcl.Diagnostics {
		return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Cannot use the module", Detail: ended(err), Subject: block.source.Ptr()}}
	}
	if block.remote == nil {
		dir := filepath.Join(from, block.Source)
		if root, remote := r.rootOf(from); remote && !within(root, dir) {
			return "", refused(fmt.Errorf("the path %s leaves the repository of the module, %s", block.Source, root))
		}
		return dir, nil
	}
	key := block.remote.Key()
	root, ok := r.entered[key]
	switch {
	case ok:
	case r.saved != nil:
		if root, ok = r.saved.Modules[key]; !ok {
			return "", refused(errNotSaved(key))
		}
	default:
		tree, err := r.modules.Open(block.remote, r.trusted)
		if err != nil {
			return "", refused(fmt.Errorf("%s: %w", key, err))
		}
		root = tree.Root
		r.trees[root] = tree
	}
	r.entered[key] = root
	return filepath.Join(root, block.remote.Dir), nil
}

// listRemote returns the paths of the configuration files of a directory of a
// remote module.
func (r *reader) listRemote(root, dir string) ([]string, hcl.Diagnostics) {
	names, err := r.trees[root].List(strings.TrimPrefix(dir[len(root):], "/"))
	if err != nil {
		return nil, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Cannot read the module", Detail: ended(err)}}
	}
	var paths []string
	for _, name := range names {
		if isConfiguration(name) {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	if len(paths) == 0 {
		return nil, noFile(dir)
	}
	return paths, nil
}

// list returns the paths of the configuration files of a directory.
func (r *reader) list(dir string) ([]string, hcl.Diagnostics) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if paths, ok := r.lists[dir]; ok {
		return paths, nil
	}
	if r.saved != nil {
		paths, ok := r.saved.Lists[dir]
		if !ok {
			return nil, notSaved(dir)
		}
		r.lists[dir] = paths
		return paths, nil
	}
	var paths []string
	var diags hcl.Diagnostics
	if root, remote := r.rootOf(dir); remote {
		paths, diags = r.listRemote(root, dir)
	} else {
		paths, diags = list(dir)
	}
	if !diags.HasErrors() {
		r.lists[dir] = paths
	}
	return paths, diags
}

// ParseHCLFile reads a configuration file.
func (r *reader) ParseHCLFile(path string) (*hcl.File, hcl.Diagnostics) {
	if r.saved == nil {
		root, remote := r.rootOf(path)
		if !remote {
			return r.Parser.ParseHCLFile(path)
		}
		text, err := r.trees[root].Read(path[len(root)+1:])
		if err != nil {
			return nil, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Cannot read the module", Detail: ended(err)}}
		}
		return r.ParseHCL(text, path)
	}
	text, ok := r.saved.Files[path]
	if !ok {
		return nil, notSaved(path)
	}
	return r.ParseHCL(text, path)
}

// text returns the path and the content of a text file that a function reads.
func (r *reader) text(dir, path string) (string, string, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	key := dir + "\x00" + path
	if content, ok := r.texts[key]; ok {
		return pathFrom(dir, path), content, nil
	}
	if r.saved != nil {
		content, ok := r.saved.Texts[key]
		if !ok {
			return pathFrom(dir, path), "", errNotSaved(pathFrom(dir, path))
		}
		r.texts[key] = content
		return pathFrom(dir, path), content, nil
	}
	read := os.ReadFile
	if root, remote := r.rootOf(dir); remote {
		// It only sees its repository, whatever its caller gives.
		if filepath.IsAbs(path) || !within(root, filepath.Join(dir, path)) {
			return path, "", fmt.Errorf("a remote module only reads the files of its repository, and %s is not one of them: its caller can give it what a file holds", path)
		}
		read = func(path string) ([]byte, error) { return r.trees[root].Read(path[len(root)+1:]) }
	}
	path, content, err := readText(dir, path, read)
	if err == nil {
		r.texts[key] = content
	}
	return path, content, err
}

// Again evaluates the configuration again, once its engine knows more values.
func (c *Config) Again() (*Config, hcl.Diagnostics) {
	if c.again != nil {
		return c.again()
	}
	return evaluate(c.parser, c.dir, c.inputs, c.values, c.Engine)
}
