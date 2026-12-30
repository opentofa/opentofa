// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package plan compares the configuration, the state and the machines, and
// applies the difference.
package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
)

// Action is what a change does.
type Action string

// The actions.
const (
	// None leaves a resource that is already as declared.
	None Action = "no change"
	// Create makes an object that is absent.
	Create Action = "create"
	// Update changes an object in place.
	Update Action = "update"
	// Replace deletes an object and makes another one elsewhere.
	Replace Action = "replace"
	// Delete removes an object that is no longer declared.
	Delete Action = "delete"
	// Refresh records what changed outside of what is declared.
	Refresh Action = "refresh"
	// Adopt starts to manage an object that is already as declared.
	Adopt Action = "adopt"
	// Run does an action.
	Run Action = "run"
	// Rename keeps an object under another address.
	Rename Action = "rename"
	// Forget stops managing an object without touching the machine.
	Forget Action = "forget"
)

// Change is what happens to a resource.
type Change struct {
	Address string
	Host    string
	Action  Action
	// Recorded is the resource in the state, nil when it is not managed yet.
	Recorded *state.Resource
	// Former is the address the resource had before, when it was renamed.
	Former string
	// Drifted tells whether the object changed since it was last applied.
	Drifted bool
	// keptDrift is what may have changed without being shown, nil for nothing.
	keptDrift *resource.Kept
	// matchedDrift is what may have changed in the texts without being shown, and
	// sameContent tells that the content only changed there.
	matchedDrift *resource.Matches
	sameContent  bool
	// Applied is the content last applied, nil when it is not kept.
	Applied []byte
	// Actual is the object found on the machine, nil when it is absent.
	Actual *resource.Object
	// Previous is the object that a replacement deletes, nil when it is
	// already absent.
	Previous *resource.Object
	// Desired is the declared object, nil when nothing is declared.
	Desired *resource.Object

	kind resource.Type
	// target is what is declared, empty when nothing is.
	target target
	// keeps tells that the object exists: what is ignored stays as it is. Its options
	// are then those of keptFrom, the resource of the state that has this object, nil
	// when there is none.
	keeps    bool
	keptFrom *state.Resource
	// matched holds the names of the arguments whose text only differs in what is
	// ignored: it stays as it was found.
	matched []string
	// absent tells that the object to delete is already gone.
	absent bool
	// afterPurge tells that a package of the machine was purged before this change,
	// maybe with the object to delete.
	afterPurge bool
	// brought is what came with the recorded object.
	brought map[string]string
	// foreign tells that the object was there before tofa managed it.
	foreign bool
	// sensitive tells that the declared content must not be shown.
	sensitive bool
	// reveals shows it all the same, for the time of a text.
	reveals bool
	// rollback is the number of seconds after which the change is undone when
	// the machine can no longer be reached. undo holds how, once it is made.
	rollback int
	// createOnly tells that an object that exists is left as it is.
	createOnly bool
	// optionsChanged tells that the object will be written or deleted another way.
	optionsChanged bool
	undo           []agent.Request
	// unanswered tells why the machine cannot tell yet whether the object is
	// there, nil when it can: the apply reads it again.
	unanswered *resource.Unanswered
	// unprotected tells that nothing can be undone for an action that asks for
	// it.
	unprotected bool
	// at is where the object is declared, or last was when it no longer is;
	// before is where the object to replace is.
	at, before place
	dependsOn  []string
	// replacedBy holds what asks for another object with replace_triggered_by, and
	// inPlace tells that it is made where the former one was.
	replacedBy []string
	inPlace    bool
	// asked tells why the object is to be replaced when no change needs it, empty when
	// it is not.
	asked string
	// former is the address of the resource whose former object this change deletes.
	// formerChange is this change, for the one that makes the new object first, and
	// firstFor the resource whose create_before_destroy asks for it.
	former       string
	formerChange *Change
	firstFor     string
	// keptFor is what is set aside and still needs this former object, which stays.
	keptFor, keptAs string
	// rules are those of the lifecycle of the resource.
	rules config.Rules
	// operation is set for an action. The causes are the changes that trigger
	// it; pending tells that it was triggered before and not done.
	operation *config.Action
	causes    []string
	pending   bool
	// afterRemovals holds what triggers the action once it is removed, and
	// removals what does it in this plan. onDelete tells that the state keeps the
	// action for that, and gone that it is no longer declared.
	afterRemovals, removals []string
	onDelete, gone          bool
	// object is set for an object of a provider, which is on no machine.
	object *object
	// deferred is set when some values are only known during the apply.
	deferred *deferred
	// onlyRecords tells that the state gets what was found, and nothing else changes.
	onlyRecords bool
	// restarts tells that the machine restarts to run the system that this change is about, and
	// after is the system that this change waits for, nil for none.
	restarts bool
	after    *awaited
	// result tells how the apply of the change ended, empty as long as it did not.
	result state.Result
}

// Plan is a list of changes, in the order they are applied.
type Plan struct {
	Changes []*Change
	// WaveSize is the number of machines to change before the next ones, which
	// wait for their success. Without it, no machine waits for another.
	WaveSize int
	// MaxFailures is how many machines of a wave may fail before the next ones are not
	// changed.
	MaxFailures Limit

	// mutex protects the state while the changes are made.
	mutex sync.Mutex
	// recorder writes the state for the changes that end together.
	recorder recorder
	state    *state.State
	store    *state.Store
	machines *machines
	// files are the paths of the managed files, by machine.
	files map[string]map[string]bool
	// awaited holds the systems that machines do not run yet, by endpoint, and early what is
	// managed before.
	awaited map[string]*awaited
	early   map[string]bool
	// outputs are the declared outputs, nil when the plan leaves them.
	outputs map[string]*state.Output
	// later holds the names of the outputs that are known after the changes.
	later map[string]bool
	// conditions are those that are checked during the apply.
	conditions map[config.Moment]*config.Result
	// configuration tells how to reach the hosts of the state.
	configuration *config.Config
	// rules are those of the lifecycles, also of what is no longer declared.
	rules *config.BlockRules
	// engine runs the providers, nil when there is none.
	engine *Engine
	// evaluating protects the configuration as the changes made so far give it,
	// whose generation is the one of the engine.
	evaluating sync.Mutex
	current    *config.Config
	generation int
	// options are those that the plan was made with.
	options Options
	// aside is what the plan leaves as it is because of the machines that are away, and
	// waiting holds the actions among them, which its changes may trigger.
	away    []Away
	aside   []Aside
	waiting []*Change
	// keptOutputs names the outputs that are not what they would be without a choice.
	keptOutputs []string
	// unfinished holds the names of the hosts that a rollout before did not finish, and that
	// this one does not either.
	unfinished []string
	// replaced holds, by change, what is set aside and that replace_triggered_by of its
	// lifecycle asks to replace for it.
	replaced map[string][]string
	// alone tells that the plan only does one action, whatever has changed.
	alone bool
	// changing holds the outputs to change, for the history of the state.
	changing []state.EntryChange
	// madeAt is when the plan was first described or saved.
	madeAt time.Time
}

// Close ends the connections to the machines, and the providers.
func (p *Plan) Close() error {
	if p.engine != nil {
		p.engine.Close()
	}
	return p.machines.close()
}

// Empty tells whether the plan has nothing to do.
func (p *Plan) Empty() bool {
	return len(p.changedOutputs()) == 0 && !slices.ContainsFunc(p.Changes, func(c *Change) bool { return c.Action != None })
}

// New compares the configuration, the state and the machines. It changes
// nothing. The plan keeps the connections to the machines until it is closed, and
// closes the engine of the configuration too.
func New(configuration *config.Config, store *state.Store, connect Connect) (*Plan, hcl.Diagnostics) {
	what := scope{declared: true, removing: true}
	return around(configuration, store, connect, what, func(configuration *config.Config, reached *machines) (*Plan, hcl.Diagnostics) {
		return compute(configuration, store, reached, what)
	})
}

func compute(configuration *config.Config, store *state.Store, reached *machines, what scope) (*Plan, hcl.Diagnostics) {
	configuration, diags := readAfterMachines(configuration, store, reached)
	if diags.HasErrors() {
		return nil, diags
	}
	engine := engineOf(configuration)
	recorded, err := savedState(configuration, store)
	if err != nil {
		return nil, append(diags, failure("Cannot read the state", err, nil))
	}
	if engine != nil && engine.follow(configuration, recorded, what) {
		// What was read since declares more of what is to be set aside.
		engine.aside.again()
		return nil, nil
	}
	if engine != nil && engine.choice.hasTargets() {
		// So does it for what is chosen.
		if diags := engine.separateChosen(configuration, recorded, what); diags.HasErrors() || engine.aside.unsettled() {
			return nil, diags
		}
	}
	waiting, diags := conditionsOf(configuration)
	if diags.HasErrors() {
		return nil, diags
	}
	declared, diags := targets(configuration)
	for _, address := range configuration.Order {
		if one := configuration.Resources[address]; one.Provider != nil {
			if one.Undetermined && !engine.leaves(address) {
				diags = append(diags, undetermined(configuration, address, one.Range))
			}
		}
	}
	actions, actionDiags := actionTargets(configuration)
	diags = append(diags, actionDiags...)
	if diags.HasErrors() {
		return nil, diags
	}
	if diags = append(diags, engine.refuseLeft(configuration, recorded, what, declared, actions)...); diags.HasErrors() {
		return nil, diags
	}
	if diags = append(diags, engine.checkReplaced(configuration, recorded)...); diags.HasErrors() {
		return nil, diags
	}
	claimed := claims(declared)
	files := managedFiles(configuration, declared, recorded)
	before := &Plan{state: recorded, store: store, machines: reached, configuration: configuration, rules: configuration.BlockRules(), engine: engine, files: files}
	if diags = append(diags, before.refuseSystems(declared, actions, claimed)...); diags.HasErrors() {
		return nil, diags
	}
	var later []target
	declared, _ = separate(engine, declared)
	actions, later = separate(engine, actions)
	for _, t := range slices.Concat(declared, actions) {
		diags = append(diags, ready(configuration, t)...)
	}
	given, unknown, outputDiags := outputs(configuration, recorded)
	if !what.declared && engine.leavesSome() {
		// What stays may still give them.
		given = recorded.Outputs
	}
	keptOutputs := engine.keptOutputs(configuration, given, recorded)
	if engine != nil && engine.nothingChosen {
		given, unknown = recorded.Outputs, nil
	}
	diags = append(diags, outputDiags...)
	rules := configuration.BlockRules()
	diags = append(diags, rules.StillDeclared()...)
	if diags.HasErrors() {
		return nil, diags
	}

	plan := &Plan{state: recorded, store: store, machines: reached, outputs: given, later: unknown, conditions: waiting, configuration: configuration, rules: rules, engine: engine, files: files, keptOutputs: keptOutputs}
	if engine != nil {
		plan.options.Replace = engine.replaced
	}
	diags = append(diags, plan.reachAll(configuration, slices.Concat(declared, actions))...)
	if diags.HasErrors() {
		return nil, diags
	}
	systems, systemDiags := plan.awaitSystems(configuration, declared, claimed)
	if diags = append(diags, systemDiags...); diags.HasErrors() {
		return nil, diags
	}
	compared := make([]*Change, len(declared))
	errs := make([]error, len(declared))
	each(len(declared), func(i int) {
		if compared[i] = systems[declared[i].address()]; compared[i] != nil {
			return
		}
		if t := declared[i]; t.reachable && t.key != "" && t.declared.Privileged.IsKnown() && t.declared.CreateOnly.IsKnown() {
			compared[i], errs[i] = plan.compare(configuration, t, claimed)
		} else {
			compared[i], errs[i] = plan.postpone(configuration, t)
		}
	})
	for i, err := range errs {
		if err != nil {
			t := declared[i].declared
			diags = append(diags, failure("Cannot read "+t.Address(), err, t.Range.Ptr()))
		}
	}
	renamed := map[string]bool{}
	changes := plan.objectChanges(configuration)
	for _, change := range compared {
		if change == nil {
			continue
		}
		changes[change.Address] = change
		if change.Former != "" {
			renamed[change.Former] = true
		}
	}
	for _, address := range configuration.Order {
		if change := changes[address]; change != nil {
			plan.Changes = append(plan.Changes, change)
		}
	}
	diags = append(diags, plan.replaceTriggered(configuration)...)
	plan.awaitReplacements(configuration)
	diags = append(diags, plan.protected(plan.Changes)...)
	formers, formerDiags := plan.separateFormer(configuration)
	diags = append(diags, formerDiags...)
	removed, err := plan.removals(configuration, claimed, renamed, formers)
	if err != nil {
		diags = append(diags, failure("Cannot plan the removals", err, nil))
	}
	plan.Changes = append(plan.Changes, removed...)
	diags = append(diags, plan.protected(removed)...)
	if what.declared {
		diags = append(diags, plan.refuseGone()...)
	}
	if diags.HasErrors() {
		return nil, diags
	}
	plan.awaitActions(later)
	others, checks := separateHealth(actions)
	if err := plan.addActions(others); err != nil {
		diags = append(diags, failure("Cannot plan the actions", err, nil))
		return nil, diags
	}
	if what.declared || !engine.leavesSome() {
		// A removal of some machines only does not tell which actions the others have.
		plan.dropActions(actions)
	}
	if err := plan.addGoneActions(actions); err != nil {
		diags = append(diags, failure("Cannot plan the actions", err, nil))
		return nil, diags
	}
	plan.advanceActions()
	plan.delayFormers()
	// They come after all that changes.
	if err := plan.addActions(checks); err != nil {
		diags = append(diags, failure("Cannot plan the health checks", err, nil))
		return nil, diags
	}
	if diags = append(diags, plan.holdBack()...); diags.HasErrors() {
		return nil, diags
	}
	for _, change := range plan.unexplained() {
		diags = append(diags, failure("Cannot read "+change.Address, change.unanswered, configuration.Resources[change.Address].Range.Ptr()))
	}
	return plan, diags
}

// Destroy plans the removal of all that is managed. The configuration only
// tells how to reach the hosts.
func Destroy(configuration *config.Config, store *state.Store, connect Connect) (*Plan, hcl.Diagnostics) {
	what := scope{removing: true, shape: func(configuration *config.Config) *config.Config {
		empty := *configuration
		empty.Resources, empty.Order, empty.Actions, empty.Outputs, empty.Conditions = nil, nil, nil, nil, nil
		return &empty
	}}
	plan, diags := around(configuration, store, connect, what, func(configuration *config.Config, reached *machines) (*Plan, hcl.Diagnostics) {
		return compute(configuration, store, reached, what)
	})
	if plan != nil {
		plan.options.Destroy = true
	}
	return plan, diags
}

// savedState returns the state, which the engine already has if it compares.
func savedState(configuration *config.Config, store *state.Store) (*state.State, error) {
	if engine := engineOf(configuration); engine != nil && engine.saved != nil {
		return engine.saved, nil
	}
	return store.Read()
}

// reachAll connects to the hosts of the declared resources, and reports each
// one that cannot be reached once.
func (p *Plan) reachAll(configuration *config.Config, declared []target) hcl.Diagnostics {
	var hosts []target
	seen := map[string]bool{}
	for _, t := range declared {
		if at := t.host.Endpoint() + " " + t.host.Keys; t.reachable && !seen[at] {
			seen[at] = true
			hosts = append(hosts, t)
		}
	}
	errs := make([]error, len(hosts))
	each(len(hosts), func(i int) { _, errs[i] = p.machines.get(hosts[i].host) })
	var diags hcl.Diagnostics
	for i, err := range errs {
		if err != nil {
			host := configuration.Hosts[hosts[i].declared.HostName]
			diags = append(diags, failure("Unreachable host", err, host.Range.Ptr()))
		}
	}
	return diags
}

// compare returns the change of a declared resource. Its object is known, but
// not always all of what is declared: it is then compared again later.
func (p *Plan) compare(configuration *config.Config, t target, claimed map[string]bool) (*Change, error) {
	key := t.key
	logging.Debug("comparing a resource", "address", t.declared.Address(), "host", t.declared.HostName)
	at, err := p.place(t.host, t.declared.Type, t.declared.Privileged.True())
	if err != nil {
		return nil, err
	}
	at.matches, at.early = t.matches, p.early[t.declared.Address()]
	change := &Change{
		Address:   t.declared.Address(),
		Host:      t.declared.HostName,
		Recorded:  p.state.Resources[t.declared.Address()],
		Desired:   t.object,
		kind:      t.kind,
		target:    t,
		at:        at,
		sensitive: t.sensitive,
		rollback:  rollbackOf(t),
		dependsOn: t.declared.Dependencies,
		rules:     t.declared.Rules,

		createOnly: t.declared.CreateOnly.True(),
	}
	if t.object == nil {
		change.deferred = &deferred{target: t, placed: true}
	}
	former, owner := p.formerOwner(configuration, t)
	if owner != nil && change.Recorded == nil {
		if _, declared := configuration.Resources[former]; !declared {
			change.Former, change.Recorded = former, owner
		}
	}
	at.recognise(t.kind, t.object, change.Recorded)
	if t.object != nil {
		at.needed = p.neededBy(configuration, t.host, t.kind, t.object.Attributes)
	}
	if change.at, change.after = at, at.awaits(); change.after != nil {
		change.deferred = &deferred{target: t}
	}
	if r := change.Recorded; r != nil && r.Attributes[t.kind.Key()] == key && lastHost(configuration, r).Endpoint() == t.host.Endpoint() {
		change.brought, change.keptFrom = r.Brought, r
	}
	actual, err := p.find(at, key, change.brought, change.keptFrom)
	if err != nil && !errors.As(err, &change.unanswered) {
		return nil, err
	}
	change.Actual = actual
	if t.kept != nil && actual != nil {
		change.keeps, change.Desired = true, t.existing(actual, change.keptFrom)
	}
	change.desire(change.Desired, actual)
	if owner != nil {
		change.foreign = owner.Adopted
	} else {
		change.foreign = actual != nil && !p.cameWithAnother(t.declared.Address(), t.declared.Type, t.host.Endpoint(), key)
	}
	equal := change.Desired != nil && actual.Satisfies(change.Desired) || change.createOnly && actual != nil
	if change.Recorded == nil {
		switch {
		case actual == nil:
			change.Action = Create
		case equal:
			change.Action = Adopt
		default:
			change.Action = Update
		}
		return change, nil
	}

	if change.before, err = p.lastPlace(configuration, change.Recorded); err != nil {
		return nil, err
	}
	change.before.early = at.early
	last := change.before.host.Endpoint()
	if oldKey := change.Recorded.Attributes[t.kind.Key()]; oldKey != key || last != t.host.Endpoint() {
		change.Action = Replace
		// The old object stays when another resource now manages it.
		if change.rules.Spared || claimed[claim(last, t.declared.Type, oldKey)] || !removable(t.kind, change.Recorded) || change.before.awaits() != nil {
			return change, nil
		}
		if t.matches != nil {
			change.before.matches = t.matches
		}
		if change.Previous, err = p.find(change.before, oldKey, change.Recorded.Brought, change.Recorded); err != nil {
			return nil, err
		}
		return change, p.drift(change, change.Previous, nil, change.before.matches)
	}
	if change.after != nil {
		change.Action = Create
		return change, nil
	}
	if change.unanswered != nil {
		change.Action = None
		if change.Former != "" {
			change.Action = Rename
		}
		return change, nil
	}
	switch {
	case actual == nil:
		change.Action = Create
	case equal:
		change.Action = None
	default:
		change.Action = Update
	}
	change.optionsChanged = change.Desired != nil && !maps.Equal(change.Recorded.Options, change.Desired.Options)
	if change.createOnly && actual != nil {
		if change.optionsChanged {
			change.Action = Refresh
		}
		if change.Former != "" {
			change.Action = Rename
		}
		return change, nil
	}
	if err := p.drift(change, actual, t.kept, t.matches); err != nil {
		return nil, err
	}
	if equal && (change.optionsChanged || change.Drifted && !change.Desired.Satisfies(actual)) {
		change.Action = Refresh
	}
	if change.Action == None && change.Former != "" {
		change.Action = Rename
	}
	return change, nil
}

// unexplained returns the changes whose machine cannot tell whether their
// object is there, although nothing that they depend on changes.
func (p *Plan) unexplained() []*Change {
	var list []*Change
	changing := make([]bool, len(p.Changes))
	for i, change := range p.Changes {
		for j, other := range p.Changes[:i] {
			changing[i] = changing[i] || changing[j] && change.follows(other)
		}
		if change.unanswered != nil && !changing[i] {
			list = append(list, change)
		}
		switch change.Action {
		case Create, Update, Replace, Delete, Run:
			changing[i] = changing[i] || change.unanswered == nil
		}
	}
	return list
}

// formerOwner returns the resource of the state, under any other address, that
// manages the object of a declared one.
func (p *Plan) formerOwner(configuration *config.Config, t target) (former string, owner *state.Resource) {
	key := t.kind.Key()
	for address, recorded := range p.state.Resources {
		// The first one by address, without sorting them all for each resource.
		if (owner == nil || address < former) && recorded.Attributes[key] == t.key && recorded.Type == t.declared.Type && address != t.declared.Address() &&
			lastHost(configuration, recorded).Endpoint() == t.host.Endpoint() {
			former, owner = address, recorded
		}
	}
	return former, owner
}

// cameWithAnother tells whether an object came with one of the resources of
// the state on the same machine.
func (p *Plan) cameWithAnother(address, typeName, endpoint, key string) bool {
	for other, recorded := range p.state.Resources {
		if _, ok := recorded.Brought[key]; ok && other != address && recorded.Type == typeName && lastHost(p.configuration, recorded).Endpoint() == endpoint {
			return true
		}
	}
	return false
}

// removals returns the changes of the resources that are no longer
// declared nor renamed, each one before those it depends on.
func (p *Plan) removals(configuration *config.Config, claimed, renamed map[string]bool, formers map[string]*Change) ([]*Change, error) {
	dependencies := map[string][]string{}
	for address, dependsOn := range managed(p.state) {
		if _, ok := configuration.Resources[address]; !ok && !p.engine.leaves(address) {
			dependencies[address] = dependsOn
		}
	}
	for address, former := range formers {
		dependencies[address] = former.dependsOn
	}
	addresses, err := orderRemovals(dependencies)
	if err != nil {
		return nil, err
	}

	var changes []*Change
	for _, address := range addresses {
		if formers[address] != nil {
			changes = append(changes, formers[address])
			continue
		}
		if p.engine.leaves(address) {
			continue
		}
		if _, declared := configuration.Resources[address]; !declared && p.state.Objects[address] != nil {
			if p.engine == nil {
				return nil, fmt.Errorf("%s belongs to a provider, and nothing runs the providers", address)
			}
			o, err := p.engine.removed(address)
			if err != nil && p.engine.aside.unsettled() {
				// The plan is made again: the other machines are found first.
				continue
			}
			if err != nil {
				return nil, err
			}
			rules := p.rulesOf(address, o.recorded.Spared)
			if rules.Spared {
				o.action = Forget
			}
			changes = append(changes, &Change{Address: address, Action: o.action, dependsOn: o.recorded.DependsOn, rules: rules, object: o, former: formerOf(address)})
			continue
		}
		recorded := p.state.Resources[address]
		if _, ok := configuration.Resources[address]; ok || recorded == nil || renamed[address] {
			continue
		}
		kind, ok := resource.Lookup(recorded.Type)
		if !ok {
			return nil, fmt.Errorf("%s has the unknown type %q in the state", address, recorded.Type)
		}
		change := &Change{
			Address:   address,
			Host:      recorded.Host,
			Action:    Forget,
			Recorded:  recorded,
			kind:      kind,
			dependsOn: recorded.DependsOn,
			rules:     p.rulesOf(address, recorded.Spared),
			former:    formerOf(address),
		}
		changes = append(changes, change)
	}
	errs := make([]error, len(changes))
	each(len(changes), func(i int) {
		if changes[i].object == nil && formers[changes[i].Address] == nil {
			errs[i] = p.compareRemoved(configuration, changes[i], claimed)
		}
	})
	return changes, errors.Join(errs...)
}

// compareRemoved completes the change of a resource that is no longer
// declared.
func (p *Plan) compareRemoved(configuration *config.Config, change *Change, claimed map[string]bool) (err error) {
	if change.at, err = p.lastPlace(configuration, change.Recorded); err != nil || change.rules.Spared {
		return err
	}
	if change.at.awaits() != nil {
		change.absent = true
		return nil
	}
	key := change.Recorded.Attributes[change.kind.Key()]
	if claimed[claim(change.at.host.Endpoint(), change.Recorded.Type, key)] || !removable(change.kind, change.Recorded) {
		return nil
	}
	// It is removed with the other one, once nothing needs it.
	if p.cameWithAnother(change.Address, change.Recorded.Type, change.at.host.Endpoint(), key) {
		return nil
	}
	change.brought = change.Recorded.Brought
	if change.Actual, err = p.find(change.at, key, change.brought, change.Recorded); err != nil || change.Actual == nil {
		change.absent = err == nil
		return err
	}
	change.Action = Delete
	return p.drift(change, change.Actual, nil, change.at.matches)
}

// drift compares an object with what was last applied, except what is kept and what
// is ignored in the texts.
func (p *Plan) drift(change *Change, actual *resource.Object, kept *resource.Kept, matches *resource.Matches) error {
	applied := change.Recorded
	change.keptDrift, change.matchedDrift = kept, matches
	same := actual != nil && sameAttributes(actual, applied, kept, matches) && sameBrought(actual, applied, kept)
	change.Drifted = !same || !keptContent(actual, applied, kept) && actual.Digest() != digest(applied)
	if digest(applied) == "" {
		return nil
	}
	content, err := p.store.Content(digest(applied))
	if errors.Is(err, fs.ErrNotExist) {
		// Only its sum is known. What is there may still be what is declared, except
		// what is ignored.
		if actual != nil && actual == change.Actual && change.matchedContent() {
			change.sameContent, change.Drifted = true, !same
		}
		return nil
	}
	if err != nil {
		return err
	}
	// The files managed on their own may not be the same ones as before.
	change.Applied = change.last().own(content)
	if actual != nil && matches.SameContent(change.Applied, actual.Content) {
		change.sameContent, change.Drifted = true, !same
	}
	return nil
}

// sameAttributes tells whether an object still has the attributes last applied.
// One that an older version did not record is not a drift.
func sameAttributes(actual *resource.Object, applied *state.Resource, kept *resource.Kept, matches *resource.Matches) bool {
	for name, value := range applied.Attributes {
		if !kept.Attribute(name) && !matches.SameAttribute(name, actual.Attributes[name], value) {
			return false
		}
	}
	return true
}

// removable tells whether a resource of the state is deleted from the machine
// once it is no longer declared.
func removable(kind resource.Type, recorded *state.Resource) bool {
	if custom, ok := kind.(resource.Custom); ok && !custom.CanDelete(recorded.Options) {
		return false
	}
	return kind.Removable(recorded.Adopted)
}

// last returns where the object last applied is.
func (c *Change) last() place {
	if c.before.machine != nil {
		return c.before
	}
	return c.at
}

// digest returns the sum of the content last applied.
func digest(recorded *state.Resource) string {
	if len(recorded.Versions) == 0 {
		return ""
	}
	return recorded.Versions[0].SHA256
}

func failure(summary string, err error, subject *hcl.Range) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: summary, Detail: strings.TrimSuffix(err.Error(), ".") + ".", Subject: subject}
}
