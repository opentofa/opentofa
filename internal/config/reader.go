// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

// reader reads each file and each directory once: a configuration that is
// evaluated again is still the one that was read first.
type reader struct {
	*hclparse.Parser
	mutex sync.Mutex
	lists map[string][]string
	texts map[string]string
	// saved is where the files come from, nil for the disk.
	saved *Snapshot
}

func newReader() *reader {
	return &reader{Parser: hclparse.NewParser(), lists: map[string][]string{}, texts: map[string]string{}}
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
	paths, diags := list(dir)
	if !diags.HasErrors() {
		r.lists[dir] = paths
	}
	return paths, diags
}

// ParseHCLFile reads a configuration file.
func (r *reader) ParseHCLFile(path string) (*hcl.File, hcl.Diagnostics) {
	if r.saved == nil {
		return r.Parser.ParseHCLFile(path)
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
	path, content, err := readText(dir, path)
	if err == nil {
		r.texts[key] = content
	}
	return path, content, err
}

// Again evaluates the configuration again, once its engine knows more values.
func (c *Config) Again() (*Config, hcl.Diagnostics) {
	return evaluate(c.parser, c.dir, c.inputs, c.values, c.Engine)
}
