// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/msgpack"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

const (
	savedKind   = "tofa plan"
	savedFormat = 1
)

// ErrStale reports a saved plan that no longer is what would be done.
var ErrStale = errors.New("make the plan again")

// Saved is a plan in a file, to show and apply it later. It has all that the
// plan was made from, except the machines: applying it makes the plan again,
// without the configuration, and refuses it when it is not the same one.
type Saved struct {
	Kind   string    `json:"kind"`
	Format int       `json:"format"`
	MadeAt time.Time `json:"made_at"`
	// Configuration is what the configuration read.
	Configuration *config.Snapshot `json:"configuration"`
	// Home is the directory next to which the state is, and Bucket the bucket that
	// has it, nil for this computer.
	Home   string        `json:"home"`
	Bucket *state.Bucket `json:"bucket,omitempty"`
	// Clear tells that the configuration keeps its state in clear. This file is
	// then in clear too.
	Clear bool `json:"clear,omitempty"`
	// Sealed tells that the file that was read is encrypted.
	Sealed bool `json:"-"`
	// Commit is the commit of git that the configuration was at, empty when it is not
	// known.
	Commit string `json:"commit,omitempty"`
	// State is the sum of the state.
	State string `json:"state"`
	// Options tell which plan was made.
	Options Options `json:"options,omitzero"`
	// Locks are the versions of the providers.
	Locks registry.Locks `json:"locks,omitempty"`
	// Remote holds the outputs of the other configurations, by place.
	Remote map[string]map[string]*state.Output `json:"remote,omitempty"`
	// Changes holds the action and the sum of the changes by address.
	Changes map[string]savedChange `json:"changes"`
	// Away holds the machines that could not be reached, and Aside what the plan leaves
	// as it is because of them.
	Away    []Away  `json:"away,omitempty"`
	Aside   []Aside `json:"aside,omitempty"`
	Outputs string  `json:"outputs"`
	// Text and JSON show the plan, without what must not be shown.
	Text string          `json:"text"`
	JSON json.RawMessage `json:"json"`
}

type savedChange struct {
	Action Action `json:"action"`
	Sum    string `json:"sum"`
}

// Save returns the plan as it is kept in a file. The home is the directory next to
// which the state is, and the sum the one of the state that it was made from.
func (p *Plan) Save(home, sum string, locks registry.Locks) (*Saved, error) {
	configuration, err := p.configuration.Snapshot()
	if err != nil {
		return nil, err
	}
	saved := &Saved{Kind: savedKind, Format: savedFormat, MadeAt: p.date(),
		Configuration: configuration, Home: home, Bucket: p.store.Bucket(), Clear: p.store.IsInClear(), State: sum, Options: p.options, Locks: locks, Away: p.away, Aside: p.aside}
	if p.engine != nil {
		saved.Remote = p.engine.remote.saved
	}
	var text strings.Builder
	if err = p.Show(&text); err != nil {
		return nil, err
	}
	saved.Text = text.String()
	if saved.JSON, err = p.describe(saved.MadeAt); err != nil {
		return nil, err
	}
	saved.Changes, saved.Outputs, err = p.sums()
	return saved, err
}

// Write puts the plan in a file, encrypted as the state is. It only replaces another plan.
func (s *Saved) Write(path, keyFile string) (keyCreated bool, err error) {
	return writeSaved(path, keyFile, s.Clear, s)
}

func writeSaved(path, keyFile string, inClear bool, saved any) (keyCreated bool, err error) {
	if _, err := os.Lstat(path); err == nil {
		if _, _, err := ReadSaved(path, keyFile); err != nil {
			return false, fmt.Errorf("%s already exists and is not replaced: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if inClear {
		text, err := state.Readable(saved)
		if err != nil {
			return false, err
		}
		return false, state.WriteClear(path, text)
	}
	text, err := json.Marshal(saved)
	if err != nil {
		return false, err
	}
	return state.WriteSealed(path, keyFile, text)
}

// ReadSaved reads the plan of a file: the one of a configuration, or the one of a stack.
// The other one is nil.
func ReadSaved(path, keyFile string) (*Saved, *SavedStack, error) {
	text, sealed, err := state.ReadSealed(path, keyFile)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, state.ErrNoKey) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, fmt.Errorf("this is not a saved plan that the key can read: %w", err)
	}
	// The values that it keeps as JSON are given as they were before they were
	// indented.
	var compact bytes.Buffer
	if json.Compact(&compact, text) == nil {
		text = compact.Bytes()
	}
	var header struct {
		Kind   string
		Format int
	}
	err = json.Unmarshal(text, &header)
	format, isStack := savedFormat, header.Kind == savedStackKind
	if isStack {
		format = savedStackFormat
	}
	if err != nil || !isStack && header.Kind != savedKind {
		return nil, nil, fmt.Errorf("this is not a saved plan: %s", path)
	}
	if header.Format != format {
		return nil, nil, fmt.Errorf("%s has the format %d and this version reads the format %d", path, header.Format, format)
	}
	if isStack {
		stack := &SavedStack{Sealed: sealed}
		if err := json.Unmarshal(text, stack); err != nil {
			return nil, nil, fmt.Errorf("this is not a saved plan: %s", path)
		}
		return nil, stack, nil
	}
	saved := &Saved{Sealed: sealed}
	if err := json.Unmarshal(text, saved); err != nil {
		return nil, nil, fmt.Errorf("this is not a saved plan: %s", path)
	}
	return saved, nil, nil
}

// CheckState refuses a state that is not the one that the plan was made from.
func (s *Saved) CheckState(current *state.State) error {
	sum, err := current.Sum()
	if err == nil && sum != s.State {
		err = fmt.Errorf("the state changed since the plan was made, on %s: %w", s.MadeAt.Local().Format("2006-01-02 15:04:05 -0700"), ErrStale)
	}
	return err
}

// RemoteOutputs returns the outputs of another configuration as the plan read
// them.
func (s *Saved) RemoteOutputs(source *config.RemoteState) (map[string]*state.Output, error) {
	outputs, ok := s.Remote[remotePlace(source)]
	if !ok {
		return nil, errors.New("its outputs are not in the saved plan")
	}
	return outputs, nil
}

// Check refuses a plan that is not the saved one: a machine, or an object of a
// provider, changed since.
func (s *Saved) Check(now *Plan) error {
	changes, outputs, err := now.sums()
	if err != nil {
		return err
	}
	if !s.Options.sameAs(now.options) {
		return fmt.Errorf("this plan was not made with the same options, and nothing was done: %w", ErrStale)
	}
	all := maps.Clone(changes)
	maps.Copy(all, s.Changes)
	var different []string
	for _, address := range slices.Sorted(maps.Keys(all)) {
		before, after := s.Changes[address], changes[address]
		switch {
		case before == after:
		case before.Action == after.Action:
			different = append(different, fmt.Sprintf("  %s: %s, but not from or to the same thing", address, after.Action))
		default:
			different = append(different, fmt.Sprintf("  %s: %s, and now %s", address, orNone(before.Action), orNone(after.Action)))
		}
	}
	for _, one := range s.Aside {
		if !slices.ContainsFunc(now.aside, func(other Aside) bool { return other.Address == one.Address }) {
			different = append(different, "  "+one.Address+": set aside, and no longer")
		}
	}
	for _, one := range now.aside {
		if !slices.ContainsFunc(s.Aside, func(other Aside) bool { return other.Address == one.Address }) {
			different = append(different, "  "+one.Address+": set aside now")
		}
	}
	if len(different) == 0 && outputs != s.Outputs {
		different = append(different, "  the outputs")
	}
	if len(different) > 0 {
		return fmt.Errorf("what is there changed since the plan was made, and nothing was done: %w\n%s", ErrStale, strings.Join(different, "\n"))
	}
	return nil
}

func orNone(action Action) Action {
	if action == "" {
		return None
	}
	return action
}

// sums returns the sums of the changes and of the outputs. They cover what is
// done, and what is there before.
func (p *Plan) sums() (map[string]savedChange, string, error) {
	changes := map[string]savedChange{}
	for _, change := range p.Changes {
		sum, err := change.sum()
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", change.Address, err)
		}
		changes[change.Address] = savedChange{Action: change.Action, Sum: sum}
	}
	outputs, err := sumOf(struct {
		Outputs map[string]*state.Output
		Later   map[string]bool
	}{p.outputs, p.later})
	return changes, outputs, err
}

func sumOf(value any) (string, error) {
	text, err := json.Marshal(value)
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:]), err
}

func (c *Change) sum() (string, error) {
	covered := struct {
		Host, Endpoint, Before, Former                   string
		Action                                           Action
		Actual, Previous, Desired                        *resource.Object
		Privileged, Drifted, Foreign, Sensitive          bool
		CreateOnly, OptionsChanged, Pending, Unprotected bool
		Deferred, Placed, Unanswered                     bool
		Rollback                                         int
		Causes, Removals, DependsOn, Triggers            []string
		OnDelete                                         bool
		Values                                           map[string][]byte
		ObjectCauses                                     []string
		Machine                                          string   `json:",omitempty"`
		Spared                                           bool     `json:",omitempty"`
		ReplacedBy                                       []string `json:",omitempty"`
		Asked                                            string   `json:",omitempty"`
		HostKey, BeforeKey                               string   `json:",omitempty"`
		Restarts, Installs                               bool     `json:",omitempty"`
		AfterSystem                                      string   `json:",omitempty"`
	}{
		Host: c.Host, Endpoint: c.at.host.Endpoint(), Before: c.before.host.Endpoint(), Former: c.Former, Action: c.Action,
		Actual: c.rest(c.Actual), Previous: c.before.matches.Erase(c.Previous), Desired: c.rest(c.Desired),
		Privileged: c.at.privileged, Drifted: c.Drifted, Foreign: c.foreign, Sensitive: c.sensitive,
		CreateOnly: c.createOnly, OptionsChanged: c.optionsChanged, Pending: c.pending, Unprotected: c.unprotected,
		Deferred: c.deferred != nil, Placed: c.deferred != nil && c.deferred.placed, Rollback: c.rollback,
		Unanswered: c.unanswered != nil,
		Causes:     c.causes, Removals: c.removals, OnDelete: c.onDelete, DependsOn: c.dependsOn,
		Spared: c.rules.Spared, ReplacedBy: c.replacedBy, Asked: c.asked,
		HostKey: c.at.host.Keys, BeforeKey: c.before.host.Keys,
		Restarts: c.restarts, Installs: c.after != nil && c.after.installs, AfterSystem: c.afterSystem(),
	}
	if c.operation != nil {
		covered.Triggers = c.operation.Triggers
	}
	values := map[string]cty.Value{}
	if d := c.deferred; d != nil {
		values["deferred"], values["host"] = d.target.declared.Value, d.host
	}
	if o := c.object; o != nil {
		covered.ObjectCauses, covered.Machine, covered.Asked = o.causes, o.machine, o.asked
		ignored := o.ignored
		if o.action == Replace {
			ignored = provider.Ignored{}
		}
		// What is ignored may change until the apply.
		values["found"], values["declared"] = o.ignored.Without(ignored.Keep(o.declared, o.found.Value)), o.declared
		if o.planned != nil {
			values["planned"] = ignored.Keep(o.declared, o.planned.Value)
		}
	}
	covered.Values = map[string][]byte{}
	for name, value := range values {
		if value == cty.NilVal {
			continue
		}
		value, _ = value.UnmarkDeep()
		packed, err := msgpack.Marshal(value, cty.DynamicPseudoType)
		if err != nil {
			return "", err
		}
		covered.Values[name] = packed
	}
	return sumOf(covered)
}
