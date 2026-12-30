// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/state"
)

// object is an object of a provider, compared with what is declared.
type object struct {
	source   *config.Source
	typeName string
	// recorded is the object in the state, nil when it is not managed yet, and
	// last its value.
	recorded *state.Object
	last     cty.Value
	// ignored is what keeps the value that was found, and masked the last value
	// with these parts as they were found: their changes are not told.
	ignored provider.Ignored
	masked  cty.Value
	// found is the object as it is, whose value is null when it is absent.
	found provider.Object
	// declared is null for an object that is no longer declared.
	declared cty.Value
	// planned is what the object becomes. It is nil when the configuration of
	// the provider is not known yet.
	planned *provider.Planned
	action  Action
	// causes are the attributes whose change needs another object.
	causes []string
	// asked tells why the object is to be replaced when no change needs it.
	asked string
	// sensitive holds the names of the attributes that must not be shown.
	sensitive []string
	// secret holds those whose value is kept and was sensitive.
	secret []string
	// machine is where the provider runs, empty for this computer.
	machine string
}

// former returns the last value of the object, to tell what changed since.
func (o *object) former() cty.Value {
	if o.action == Replace || o.masked == cty.NilVal {
		// The whole object goes.
		return o.last
	}
	return o.masked
}

// waits tells that a value which makes the object is not known yet.
func (o *object) waits() bool { return o.planned == nil || !o.planned.Declared.IsWhollyKnown() }

// value returns the value that the object has once the plan is applied.
func (o *object) value(schema *provider.Schema) cty.Value {
	switch {
	case o.planned == nil:
		return schema.Unknown(o.declared)
	case o.action == None:
		return o.found.Value
	}
	return o.planned.Value
}

// Compare makes the engine read the objects of a state and plan their changes,
// instead of only checking what is declared.
func (e *Engine) Compare(saved *state.State) {
	e.saved, e.before = saved, maps.Clone(saved.Objects)
	e.trust.remember(saved)
}

// Recall makes the engine give the objects as a state has them, without
// planning any change.
func (e *Engine) Recall(saved *state.State) {
	e.Compare(saved)
	e.recall = true
}

// Judges tells whether the conditions count: not for what is only removed or run.
func (e *Engine) Judges() bool { return !e.recall }

// Configure gives its configuration to a provider, once it is known. A provider
// that only checks declarations needs none.
func (e *Engine) Configure(source *config.Source, value cty.Value) hcl.Diagnostics {
	if e.saved == nil {
		return nil
	}
	e.values.Lock()
	defer e.values.Unlock()
	e.sources[source.Name] = source
	e.tunnels.use(source)
	value, _ = value.UnmarkDeep()
	where, known := e.placementOf(source)
	if !known || !value.IsWhollyKnown() {
		return nil
	}
	var before placement
	if sent := e.senders.of(source.Name); sent != nil {
		before = sent.placement
	}
	if e.unusedByTargets(source.Name) || source.RunOn == nil && e.without(source) {
		return nil
	}
	if former, ok := e.configured[source.Name]; ok && former.RawEquals(value) && before == where {
		return nil
	} else if ok {
		return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Provider configured twice", Detail: fmt.Sprintf("The configuration of the provider %q changed during the apply: plan again.", source.Name)}}
	}
	if where != (placement{}) {
		// The machine is only reached when the provider is needed.
		e.senders.place(source, where, value)
		e.configured[source.Name] = value
		return nil
	}
	running, err := e.Provider(source)
	if err != nil {
		return hcl.Diagnostics{failure("Cannot start a provider", err, source.Range.Ptr())}
	}
	diags := e.explain(source.Name, running.Configure(e.context, value))
	if diags.HasErrors() && e.lostWay(source) {
		return nil
	}
	if !diags.HasErrors() {
		e.configured[source.Name] = value
	}
	return diags
}

// Value checks what is declared, and returns the value of the object once it is
// so. What only the provider knows, after the change, is unknown.
func (e *Engine) Value(resource *config.Resource) (cty.Value, hcl.Diagnostics) {
	running, err := e.Provider(resource.Provider)
	if err != nil {
		return cty.DynamicVal, hcl.Diagnostics{failure("Cannot start a provider", err, resource.Range.Ptr())}
	}
	if diags := e.checkTriggers(resource); diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	schema := running.Resources[resource.Type]
	if e.saved == nil || resource.Undetermined {
		return schema.Unknown(resource.Declared), running.Validate(e.context, resource.Type, resource.Declared)
	}
	e.values.Lock()
	defer e.values.Unlock()
	address := resource.Address()
	if e.recall {
		recorded := e.before[address]
		if recorded == nil || recorded.Type != resource.Type {
			return schema.Unknown(resource.Declared), nil
		}
		resource.Secret = keptSecret(schema, resource, recorded)
		return running.Upgrade(e.context, resource.Type, recorded.SchemaVersion, recorded.Value)
	}
	if e.leavesObject(resource.Provider) || e.leavesTarget(address) {
		delete(e.objects, address)
		value, stale, diags := e.lastValue(running, resource)
		if e.stale == nil {
			e.stale = map[string]string{}
		}
		if delete(e.stale, address); stale != "" {
			e.stale[address] = stale
		}
		return value, diags
	}
	delete(e.stale, address)
	if e.leaves(address) || e.without(resource.Provider) {
		delete(e.objects, address)
		return schema.Unknown(resource.Declared), running.Validate(e.context, resource.Type, resource.Declared)
	}
	former := e.objects[address]
	if made, ok := e.made[address]; ok {
		resource.Secret = former.secret
		return made.Value, nil
	}
	declared, _ := resource.Declared.UnmarkDeep()
	_, configured := e.configured[resource.Provider.Name]
	if former != nil && former.declared.RawEquals(declared) && (former.planned != nil || !configured) {
		resource.Secret = former.secret
		return former.value(schema), nil
	}
	diags := running.Validate(e.context, resource.Type, declared)
	if diags.HasErrors() {
		return cty.DynamicVal, diags
	}
	if !configured && len(e.undecided()) > 0 {
		// The configuration of its provider may be known once a data source is read.
		return schema.Unknown(resource.Declared), diags
	}
	logging.Debug("comparing an object", "address", address, "provider", resource.Provider.Name)
	compared, compareDiags := e.compare(schema, address, resource, declared, former, configured)
	if diags = append(diags, e.explain(resource.Provider.Name, compareDiags)...); diags.HasErrors() {
		if e.lostWay(resource.Provider) || e.aside.unsettled() {
			return schema.Unknown(resource.Declared), nil
		}
		return cty.DynamicVal, diags
	}
	e.objects[address] = compared
	resource.Secret = compared.secret
	return compared.value(schema), diags
}

// compare plans the change of a declared object. The former comparison, when
// there is one, gives the object that was found.
func (e *Engine) compare(schema *provider.Schema, address string, resource *config.Resource, declared cty.Value, former *object, configured bool) (*object, hcl.Diagnostics) {
	none := provider.Object{Value: cty.NullVal(schema.Type())}
	o := &object{source: resource.Provider, typeName: resource.Type, recorded: e.before[address], found: none, last: none.Value, declared: declared, action: Create, machine: e.machineOf(resource.Provider.Name)}
	o.sensitive = sensitiveNames(schema, resource.Declared)
	if o.recorded != nil && o.recorded.Type != resource.Type {
		return nil, hcl.Diagnostics{failure("Another type", fmt.Errorf("the state has a %s at this address", o.recorded.Type), nil)}
	}
	if !configured {
		if o.recorded != nil {
			return nil, hcl.Diagnostics{unknownSettings(resource.Provider.Name)}
		}
		return o, nil
	}
	running, diags := e.acting(resource.Provider)
	if diags.HasErrors() {
		return nil, diags
	}
	if former != nil && former.planned != nil {
		o.last, o.found = former.last, former.found
	} else if o.recorded != nil {
		if diags = append(diags, e.read(running, o)...); diags.HasErrors() {
			return nil, diags
		}
	}
	o.ignored = resource.Keeps
	planned, planDiags := running.PlanIgnoring(e.context, resource.Type, o.found, declared, o.ignored)
	if diags = append(diags, planDiags...); diags.HasErrors() {
		return nil, diags
	}
	o.planned = planned
	if o.found.Value.IsNull() {
		return o, diags
	}
	o.masked = o.ignored.Keep(o.found.Value, o.last)
	if !o.ignored.None() {
		o.secret = keptSecret(schema, resource, o.recorded)
	}
	sensitive := union(o.sensitive, o.secret)
	for _, path := range planned.Replace {
		if changes(path, o.found.Value, planned.Value) {
			o.causes = append(o.causes, provider.PathText(path))
		}
	}
	o.causes = append(o.causes, e.replacedBy(resource)...)
	if o.recorded.Tainted {
		o.asked = askedByTaint
	} else if e.replaces(address) {
		o.asked = askedByOption
	}
	switch {
	case len(o.causes) > 0 || o.recorded.Unfinished || o.asked != "":
		o.action = Replace
		again, againDiags := running.Plan(e.context, resource.Type, none, declared)
		if diags = append(diags, againDiags...); diags.HasErrors() {
			return nil, diags
		}
		// The new object has the declared values.
		o.planned, o.secret = again, nil
	case !planned.Value.RawEquals(o.found.Value):
		o.action = Update
	case !o.found.Value.RawEquals(o.masked) || !slices.Equal(o.recorded.DependsOn, resource.Dependencies) || !slices.Equal(o.recorded.Sensitive, sensitive):
		o.action = Refresh
	default:
		o.action = None
	}
	if o.action != Replace {
		o.sensitive = sensitive
	}
	return o, diags
}

// keptSecret returns the names of the sensitive attributes of an object that keep a
// value, whatever is declared now.
func keptSecret(schema *provider.Schema, resource *config.Resource, recorded *state.Object) []string {
	return slices.DeleteFunc(resource.Keeps.Names(&schema.Block), func(name string) bool { return !slices.Contains(recorded.Sensitive, name) })
}

// union returns the names of both lists, sorted, each one once.
func union(a, b []string) []string {
	all := slices.Concat(a, b)
	slices.Sort(all)
	return slices.Compact(all)
}

// read reads an object of the state, as it was and as it is.
func (e *Engine) read(running *provider.Provider, o *object) hcl.Diagnostics {
	last, diags := running.Upgrade(e.context, o.typeName, o.recorded.SchemaVersion, o.recorded.Value)
	if diags.HasErrors() {
		return diags
	}
	if e.fromState {
		o.last, o.found = last, provider.Object{Value: last, Private: o.recorded.Private}
		return diags
	}
	found, readDiags := running.Read(e.context, o.typeName, provider.Object{Value: last, Private: o.recorded.Private})
	o.last, o.found = last, found
	return append(diags, readDiags...)
}

// removed compares an object of the state that is no longer declared.
func (e *Engine) removed(address string) (_ *object, err error) {
	e.values.Lock()
	defer e.values.Unlock()
	recorded := e.saved.Objects[address]
	source, ok := e.sources[recorded.Provider]
	if !ok {
		return nil, fmt.Errorf("%s: its provider, %q, is no longer in the configuration: keep it until the object is removed, or forget the object with tofa state rm", address, recorded.Provider)
	}
	if e.without(source) {
		return nil, errAway
	}
	defer func() {
		if err != nil {
			e.lostWay(source)
		}
	}()
	if _, ok := e.configured[recorded.Provider]; !ok {
		return nil, fmt.Errorf("%s: %s", address, unknownSettings(recorded.Provider).Detail)
	}
	running, diags := e.acting(source)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%s: %w", address, withoutPosition(diags))
	}
	schema, ok := running.Resources[recorded.Type]
	if !ok {
		return nil, fmt.Errorf("%s: the provider %q no longer has the type %q", address, recorded.Provider, recorded.Type)
	}
	o := &object{source: source, typeName: recorded.Type, recorded: recorded, declared: cty.NullVal(schema.Type()), action: Delete, sensitive: recorded.Sensitive, machine: e.machineOf(source.Name)}
	if diags := e.read(running, o); diags.HasErrors() {
		return nil, fmt.Errorf("%s: %w", address, withoutPosition(e.explain(source.Name, diags)))
	}
	if o.found.Value.IsNull() {
		o.action = Forget
	}
	return o, nil
}

// lookup returns the comparison of a declared object.
func (e *Engine) lookup(address string) *object {
	e.values.Lock()
	defer e.values.Unlock()
	return e.objects[address]
}

// settled tells that an object has its final value.
func (e *Engine) settled(address string, value provider.Object) {
	e.values.Lock()
	defer e.values.Unlock()
	e.made[address] = value
	if o := e.objects[address]; o.planned == nil || e.unread() || !o.planned.Value.RawEquals(value.Value) {
		e.generation++
	}
}

// waiting tells whether a value is only known once the changes are made.
func (e *Engine) waiting() bool {
	e.values.Lock()
	defer e.values.Unlock()
	for _, o := range e.objects {
		if o.planned == nil || o.action != None && !o.planned.Value.IsWhollyKnown() {
			return true
		}
	}
	for _, waits := range e.waits {
		if waits {
			return true
		}
	}
	return e.unread()
}

func unknownSettings(name string) *hcl.Diagnostic {
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Unknown configuration of a provider",
		Detail:   fmt.Sprintf("The configuration of the provider %q depends on what does not exist yet, and the provider is needed to read what it already manages.", name),
	}
}

// sensitiveNames returns the names of the attributes of a block that hold
// something sensitive, declared or computed.
func sensitiveNames(schema *provider.Schema, declared cty.Value) []string {
	var names []string
	marked := schema.Mark(declared, true)
	for name := range schema.Type().AttributeTypes() {
		if marked.GetAttr(name).ContainsMarked() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// changes tells whether a change gives another value to a part of an object.
func changes(path cty.Path, before, after cty.Value) bool {
	from, fromErr := path.Apply(before)
	to, toErr := path.Apply(after)
	return fromErr != nil || toErr != nil || !from.RawEquals(to)
}

// conforms tells whether a value is one that a plan announced: only what was
// unknown can differ.
func conforms(value, planned cty.Value) bool {
	switch {
	case !planned.IsKnown():
		return true
	case !value.IsKnown():
		return false
	case planned.IsNull() || value.IsNull() || planned.IsWhollyKnown():
		return value.RawEquals(planned)
	case planned.Type().IsSetType():
		// Its elements cannot be told apart.
		return true
	}
	if planned.LengthInt() != value.LengthInt() {
		return false
	}
	if planned.Type().IsObjectType() || planned.Type().IsMapType() {
		found := value.AsValueMap()
		for name, one := range planned.AsValueMap() {
			if other, ok := found[name]; !ok || !conforms(other, one) {
				return false
			}
		}
		return true
	}
	found := value.AsValueSlice()
	for i, one := range planned.AsValueSlice() {
		if !conforms(found[i], one) {
			return false
		}
	}
	return true
}

// record returns an object as the state keeps it.
func (o *object) record(made provider.Object, schema *provider.Schema, dependsOn []string) (*state.Object, error) {
	text, err := ctyjson.Marshal(made.Value, schema.Type())
	if err != nil {
		return nil, err
	}
	return &state.Object{
		Provider: o.source.Name, Type: o.typeName, SchemaVersion: schema.Version, Value: text, Private: made.Private, Sensitive: o.sensitive, DependsOn: dependsOn,
	}, nil
}

// applyObject makes the change of an object of a provider.
func (p *Plan) applyObject(change *Change, done func(*Change)) error {
	o := change.object
	if o.action != Delete && o.action != Forget && o.waits() {
		// What it depends on now has its values.
		if _, err := p.evaluate(); err != nil {
			return err
		}
		settled := p.engine.lookup(change.Address)
		if settled.waits() {
			return errors.New("it depends on a value that is still unknown")
		}
		if settled.action != o.action && settled.action != None && settled.action != Refresh && (o.action != Replace || settled.action != Update) || o.planned != nil && !conforms(settled.planned.Value, o.planned.Value) {
			return errors.New("its change is no longer the one that was planned: plan again")
		}
		o = settled
		change.Action = o.action
	}
	running, err := p.engine.Provider(o.source)
	if err != nil {
		return err
	}
	schema := running.Resources[o.typeName]
	switch o.action {
	case Create, Update, Replace, Delete:
		var diags hcl.Diagnostics
		if running, diags = p.engine.acting(o.source); diags.HasErrors() {
			return withoutPosition(diags)
		}
	}
	none := provider.Object{Value: cty.NullVal(schema.Type())}
	undeleted := false
	recorded := func(made provider.Object, unfinished, finished bool) (bool, error) {
		if made.Value.IsNull() {
			delete(p.state.Objects, change.Address)
			if finished {
				p.setPending(change)
			}
			return true, nil
		}
		recorded, err := o.record(made, schema, change.dependsOn)
		if err != nil {
			return false, err
		}
		recorded.Unfinished, recorded.Spared = unfinished, change.rules.Spared
		// Its deletion failed: it is still the same object.
		recorded.Tainted = undeleted && o.recorded.Tainted
		p.state.Objects[change.Address] = recorded
		if o.action == Replace {
			p.keepFormer(change)
		}
		if finished {
			p.setPending(change)
		}
		return true, nil
	}
	save := func(made provider.Object, unfinished, finished bool) error {
		return p.record(func() (bool, error) { return recorded(made, unfinished, finished) })
	}
	result := o.found
	// The former object is not deleted now: the state has it until there is another one.
	spared := o.action == Replace && (change.rules.Spared || change.formerChange != nil)
	switch {
	case o.action == Forget:
		result = none
	case o.action == Delete || o.action == Replace && !spared:
		left, diags := running.Apply(p.engine.context, o.typeName, o.found, provider.Object{Value: none.Value, Private: o.found.Private}, none.Value)
		if diags.HasErrors() {
			undeleted = true
			return errors.Join(withoutPosition(p.engine.explain(o.source.Name, diags)), save(left, o.recorded.Unfinished, false))
		}
		result = none
	}
	if o.action == Replace && !spared {
		if err := save(none, false, false); err != nil {
			return err
		}
	}
	if o.action == Create || o.action == Update || o.action == Replace {
		before := o.found
		if o.action == Replace {
			before = none
		}
		made, diags := running.Apply(p.engine.context, o.typeName, before, o.planned.Object, o.planned.Declared)
		if diags.HasErrors() && spared && made.Value.IsNull() {
			return withoutPosition(p.engine.tunnels.explain(o.source.Name, diags))
		} else if diags.HasErrors() {
			// What was made before the failure must not be lost.
			failed := withoutPosition(p.engine.explain(o.source.Name, diags))
			if host, lost := p.engine.lost(o.source.Name); lost && before.Value.IsNull() && made.Value.IsNull() {
				failed = fmt.Errorf("%w\nIt may have been made without being in the state: look for it on %s, then import it with tofa import, or remove it", failed, host)
			}
			return errors.Join(failed, save(made, before.Value.IsNull(), false))
		}
		result = made
	}
	// What is ignored is recorded as it is.
	if o.action != None || !o.found.Value.RawEquals(o.last) || o.recorded.Spared != change.rules.Spared {
		if err := save(result, false, o.action != None); err != nil {
			return err
		}
	}
	if o.action != Delete && o.action != Forget {
		p.engine.settled(change.Address, result)
	}
	if o.action != None {
		p.mutex.Lock()
		defer p.mutex.Unlock()
		done(change)
	}
	return nil
}

func withoutPosition(diags hcl.Diagnostics) error {
	var errs []error
	for _, diagnostic := range diags {
		if diagnostic.Severity == hcl.DiagError {
			errs = append(errs, fmt.Errorf("%s: %s", diagnostic.Summary, diagnostic.Detail))
		}
	}
	return errors.Join(errs...)
}

// evaluate returns the configuration with the values that the changes made so
// far have given.
func (p *Plan) evaluate() (*config.Config, error) {
	p.evaluating.Lock()
	defer p.evaluating.Unlock()
	p.engine.values.Lock()
	generation := p.engine.generation
	p.engine.values.Unlock()
	if p.current != nil && p.generation == generation {
		return p.current, nil
	}
	current, diags := p.configuration.Again()
	if diags.HasErrors() {
		return nil, withoutPosition(diags)
	}
	p.current, p.generation = current, generation
	return current, nil
}

// objectChanges returns the changes of the declared objects, by address.
func (p *Plan) objectChanges(configuration *config.Config) map[string]*Change {
	changes := map[string]*Change{}
	for address, declared := range configuration.Resources {
		if declared.Provider == nil || p.engine.leaves(address) {
			continue
		}
		o := p.engine.lookup(address)
		changes[address] = &Change{Address: address, Action: o.action, dependsOn: declared.Dependencies, rules: declared.Rules, object: o}
	}
	return changes
}

// managed returns the addresses of what the state has: resources and objects.
func managed(saved *state.State) map[string][]string {
	all := map[string][]string{}
	for address, recorded := range saved.Resources {
		all[address] = recorded.DependsOn
	}
	for address, recorded := range saved.Objects {
		all[address] = recorded.DependsOn
	}
	return all
}
