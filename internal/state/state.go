// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package state keeps what is managed, as it was when it was last applied.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/opentofa/opentofa/internal/agent"
)

// Directory is the name of the directory of the state, next to the
// configuration.
const Directory = ".tofa"

const (
	format   = 1
	fileName = "state.age"
	// clearName is the state of the versions that did not encrypt it.
	clearName = "state.json"
	lockName  = "lock"
)

// ErrLocked reports that another process is changing the state.
var ErrLocked = errors.New("the state is locked by another process")

// State is the list of what is managed.
type State struct {
	// Format is the version of the format of the file.
	Format int `json:"format"`
	// Serial grows each time the state is written.
	Serial int `json:"serial"`
	// Salt makes the names of the contents tell nothing about them.
	Salt []byte `json:"salt,omitempty"`
	// Resources holds the managed resources by address.
	Resources map[string]*Resource `json:"resources"`
	// Objects holds the objects of the providers by address.
	Objects map[string]*Object `json:"objects,omitempty"`
	// Pending holds the actions that were triggered and are not done yet.
	Pending map[string]bool `json:"pending,omitempty"`
	// Actions holds the actions to do once one of their triggers is removed, by
	// address: they may no longer be declared then.
	Actions map[string]*Action `json:"actions,omitempty"`
	// Undo holds, by action that can be undone, what undoes the changes made
	// since it was last done, the oldest first.
	Undo map[string][]Undo `json:"undo,omitempty"`
	// Outputs holds the outputs of the last apply by name.
	Outputs map[string]*Output `json:"outputs,omitempty"`
}

// Undo is what puts a machine back as it was before a change.
type Undo struct {
	// Machine is the endpoint of the machine.
	Machine  string          `json:"machine"`
	Requests []agent.Request `json:"requests"`
}

// Output is a value that the configuration gives.
type Output struct {
	Value json.RawMessage `json:"value"`
	Type  json.RawMessage `json:"type"`
	// Sensitive tells that the value must not be shown.
	Sensitive bool `json:"sensitive"`
}

// Resource is a managed resource.
type Resource struct {
	Type       string `json:"type"`
	Host       string `json:"host"`
	Connection string `json:"connection"`
	// Address, User and Port reach the host once it is no longer declared.
	Address string `json:"address,omitempty"`
	User    string `json:"user,omitempty"`
	Port    int    `json:"port,omitempty"`
	// Privileged tells that the resource is managed as root.
	Privileged bool `json:"privileged,omitempty"`
	// Sensitive tells that the content must not be shown.
	Sensitive bool `json:"sensitive,omitempty"`
	// Adopted tells that the object was there before it was managed.
	Adopted    bool              `json:"adopted,omitempty"`
	Attributes map[string]string `json:"attributes"`
	// Options tell how to delete the object.
	Options map[string]string `json:"options,omitempty"`
	// Brought holds the versions, by name, of what came with the object.
	Brought   map[string]string `json:"brought,omitempty"`
	DependsOn []string          `json:"depends_on,omitempty"`
	// Versions are the contents that were applied, the last one first.
	Versions []Version `json:"versions,omitempty"`
}

// Action is an action to do on a machine. The attributes of the resource are its
// arguments.
type Action struct {
	Resource
	// Triggers are the addresses of what triggers it.
	Triggers []string `json:"triggers"`
}

// Object is an object that a provider manages.
type Object struct {
	// Provider is the name of the provider.
	Provider string `json:"provider"`
	Type     string `json:"type"`
	// SchemaVersion is the version of the form of the value.
	SchemaVersion int64           `json:"schema_version"`
	Value         json.RawMessage `json:"value"`
	// Private is what the provider keeps with the object, for itself.
	Private []byte `json:"private,omitempty"`
	// Sensitive holds the names of the attributes that must not be shown.
	Sensitive []string `json:"sensitive,omitempty"`
	// Unfinished tells that the object was made and that its creation failed: it
	// is to be replaced.
	Unfinished bool     `json:"unfinished,omitempty"`
	DependsOn  []string `json:"depends_on,omitempty"`
}

// Hide replaces the values that must not be shown.
func (o *Object) Hide() error {
	o.Private = nil
	if len(o.Sensitive) == 0 {
		return nil
	}
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(o.Value, &values); err != nil {
		return err
	}
	for _, name := range o.Sensitive {
		if string(values[name]) != "null" {
			values[name] = json.RawMessage(`"sensitive"`)
		}
	}
	text, err := json.Marshal(values)
	o.Value = text
	return err
}

// Version is a content that was applied.
type Version struct {
	SHA256    string    `json:"sha256"`
	AppliedAt time.Time `json:"applied_at"`
}

// Store reads and writes the state in a directory, encrypted.
type Store struct {
	// KeyCreated tells that there was no key and that one was made.
	KeyCreated bool

	// dir is the directory of the state on this computer.
	dir     string
	files   files
	keyFile string
	// mutex protects the keys: several contents are read at the same time.
	mutex sync.Mutex
	keys  *keys
	salt  []byte
	// locked is called once the state is locked, nil for nothing.
	locked func() error
	// clear tells that the state found was not encrypted.
	clear bool
}

// NewStore returns the store of the configuration of a directory. Nothing is
// created before the first lock. The key file is created when something is
// saved for the first time.
func NewStore(configuration, keyFile string) *Store {
	dir := filepath.Join(configuration, Directory)
	return &Store{dir: dir, files: localFiles(dir), keyFile: keyFile}
}

// Lock keeps other commands from changing the state until the returned function
// is called.
func (s *Store) Lock() (unlock func() error, err error) {
	unlock, err = s.files.lock()
	if err == nil && s.locked != nil {
		if err := s.locked(); err != nil {
			return nil, errors.Join(err, unlock())
		}
	}
	return unlock, err
}

// Read returns the state, empty when nothing was applied yet.
func (s *Store) Read() (*State, error) {
	name := fileName
	text, err := s.decrypt(name)
	if errors.Is(err, fs.ErrNotExist) {
		name = clearName
		text, err = s.files.read(name)
		s.clear = err == nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return &State{Format: format, Resources: map[string]*Resource{}, Objects: map[string]*Object{}}, nil
	}
	if err != nil {
		return nil, err
	}
	state := &State{}
	if err := json.Unmarshal(text, state); err != nil {
		return nil, fmt.Errorf("%s: %w", s.files.path(name), err)
	}
	if state.Format != format {
		return nil, fmt.Errorf("%s has the format %d and this version reads the format %d", s.files.path(name), state.Format, format)
	}
	if state.Resources == nil {
		state.Resources = map[string]*Resource{}
	}
	if state.Objects == nil {
		state.Objects = map[string]*Object{}
	}
	s.salt = state.Salt
	return state, nil
}

// Write saves the state. The store must be locked.
func (s *Store) Write(state *State) error {
	if err := s.encryptContents(state); err != nil {
		return err
	}
	salt, err := s.contentSalt()
	if err != nil {
		return err
	}
	state.Salt = salt
	state.Serial++
	text, err := json.Marshal(state)
	if err != nil {
		return err
	}
	encrypted, err := s.encrypt(text)
	if err != nil {
		return err
	}
	if err := s.files.write(fileName, encrypted); err != nil {
		return err
	}
	if err := s.files.remove(clearName); err != nil {
		return err
	}
	s.clear = false
	return nil
}

// writeFile replaces a file at once, so that an interruption leaves the old
// content or the new one.
func writeFile(path string, content []byte) (err error) {
	dir := filepath.Dir(path)
	temporary, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = temporary.Close()
			_ = os.Remove(temporary.Name())
		}
	}()
	if _, err = temporary.Write(content); err != nil {
		return err
	}
	if err = temporary.Sync(); err != nil {
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if err = os.Rename(temporary.Name(), path); err != nil {
		return err
	}
	// The new name is only safe once the directory is written too.
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}
