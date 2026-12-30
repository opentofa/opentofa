// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
)

// deferred is a resource, or an action, that depends on what the changes give:
// it is compared for good once its values are known.
type deferred struct {
	target target
	// host is what is declared of its host, when it is only reached during the apply.
	host cty.Value
	// placed tells that its object is already known and was read.
	placed bool
}

// later tells whether a value that is not known yet will be, once the changes
// are made. Otherwise a variable has no value.
func later(configuration *config.Config) bool {
	engine := engineOf(configuration)
	return engine != nil && !engine.recall && len(configuration.Unset) == 0 && engine.waiting()
}

// ready checks that a resource or an action can be planned.
func ready(configuration *config.Config, t target) hcl.Diagnostics {
	switch {
	case t.known:
		return nil
	case t.declared.Undetermined:
		return hcl.Diagnostics{undetermined(configuration, t.address(), t.declared.Range)}
	case later(configuration):
		return nil
	}
	return hcl.Diagnostics{unknownValue(configuration, t.address(), t.declared.Range)}
}

func undetermined(configuration *config.Config, address string, subject hcl.Range) *hcl.Diagnostic {
	if !later(configuration) {
		return unknownValue(configuration, address, subject)
	}
	return &hcl.Diagnostic{
		Severity: hcl.DiagError,
		Summary:  "Unknown number of instances",
		Detail:   address + " has a count or a for_each that is only known after the changes: the plan cannot tell what it would make.",
		Subject:  &subject,
	}
}

func unknownValue(configuration *config.Config, address string, subject hcl.Range) *hcl.Diagnostic {
	detail := address + " depends on a variable that has no value. Give one with -var, or a default."
	if engineOf(configuration) != nil && len(configuration.Unset) == 0 {
		detail = address + " depends on a resource that does not exist yet: apply the configuration first."
	}
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: "Unknown value", Detail: detail, Subject: &subject}
}

// postpone returns the change of a resource whose machine, or whose object on
// it, is not known yet.
func (p *Plan) postpone(configuration *config.Config, t target) (*Change, error) {
	change := &Change{
		Address:   t.declared.Address(),
		Host:      t.declared.HostName,
		Action:    Create,
		Recorded:  p.state.Resources[t.declared.Address()],
		kind:      t.kind,
		sensitive: t.sensitive,
		rollback:  rollbackOf(t),
		dependsOn: t.declared.Dependencies,
		rules:     t.declared.Rules,
		deferred:  &deferred{target: t, host: unreached(configuration, t)},
	}
	var err error
	if t.reachable {
		if change.at, err = p.place(t.host, t.declared.Type, t.declared.Privileged.IsKnown() && t.declared.Privileged.True()); err != nil {
			return nil, err
		}
	}
	change.at.early = p.early[t.declared.Address()]
	change.after = change.at.awaits()
	if change.Recorded != nil {
		change.Action = Update
		change.before, err = p.lastPlace(configuration, change.Recorded)
	}
	return change, err
}

// unreached returns what is declared of a host that is only reached during the apply.
func unreached(configuration *config.Config, t target) cty.Value {
	if host := configuration.Hosts[t.declared.HostName]; host != nil && !t.reachable {
		return host.Value
	}
	return cty.NilVal
}

// settle compares a resource that was deferred, now that its values are known.
// It refuses what the plan did not announce.
func (p *Plan) settle(change *Change, expected bool) error {
	current, err := p.configuration, error(nil)
	if p.engine != nil {
		current, err = p.evaluate()
	}
	if err != nil {
		return err
	}
	declared, diags := targets(current)
	t, err := settled(declared, diags, change.Address)
	if err != nil {
		return err
	}
	if t.reachable && change.at.machine == nil {
		if err := p.arrive(current, change, t); err != nil {
			return err
		}
	}
	if change.deferred.placed && change.Actual == nil {
		// The plan announced that it is made as declared, even if one came since.
		t.kept = nil
	}
	p.mutex.Lock()
	now, err := p.compare(current, t, claims(declared))
	p.mutex.Unlock()
	if err != nil {
		return err
	}
	if now.unanswered != nil {
		return now.unanswered
	}
	if change.at.machine == nil {
		change.at = now.at
	}
	if kind, ok := t.kind.(resource.Successor); ok && !change.restarts && (now.Actual == nil || !kind.Runs(now.Actual.Attributes)) {
		return fmt.Errorf("the machine is to restart on %s, which the plan did not show: plan again", t.key)
	}
	if err := change.welcome(now, t.key); err != nil {
		return err
	}
	if loses := now.Actual.Loses(); loses != "" && loses != change.Actual.Loses() {
		return fmt.Errorf("it would erase %s, which the plan did not show: plan again", now.erased())
	}
	now.replacedBy, now.asked = change.replacedBy, change.asked
	if err := now.replaceInPlace(); err != nil {
		return err
	}
	if loss := now.loss(); loss != "" && t.declared.Rules.PreventDestroy {
		return errProtected(loss)
	}
	switch {
	case change.deferred.placed:
		if !expected && !change.rest(now.Actual).Equal(change.rest(change.Actual)) {
			return changed(t.key)
		}
	case now.Recorded == nil && now.Action == Update && !change.mayOverwrite():
		return fmt.Errorf("%s already exists, which the plan could not tell: plan again", t.key)
	}
	// The other changes read the rest while they are made.
	change.Action, change.Recorded, change.Former, change.Drifted, change.Applied = now.Action, now.Recorded, now.Former, now.Drifted, now.Applied
	change.Actual, change.Previous, change.Desired, change.brought, change.foreign = now.Actual, now.Previous, now.Desired, now.brought, now.foreign
	change.sensitive, change.rollback, change.createOnly, change.optionsChanged = now.sensitive, now.rollback, now.createOnly, now.optionsChanged
	change.at, change.before, change.inPlace = now.at, now.before, now.inPlace
	change.target, change.keeps, change.keptFrom, change.keptDrift = now.target, now.keeps, now.keptFrom, now.keptDrift
	change.matched, change.matchedDrift, change.sameContent = now.matched, now.matchedDrift, now.sameContent
	if change.formerChange != nil {
		return change.formerChange.take(change)
	}
	return nil
}

// arrive reaches a machine that the plan did not, once what its host comes after is made. The
// machine may still be starting.
func (p *Plan) arrive(current *config.Config, change *Change, t target) error {
	host := current.Hosts[t.declared.HostName]
	p.machines.trust.meet(host.Name, t.host)
	if patience := host.StartTimeout(); patience > 0 && !p.machines.isOpen(t.host) {
		p.machines.expect(t.host, patience)
		p.say("%s: waiting for %s to answer, %d seconds at most.\n", change.Address, host.Name, int(patience.Seconds()))
	}
	machine, err := p.machines.get(t.host)
	if err != nil {
		return err
	}
	if waiting := p.awaited[unknownMachine(host.Name)]; waiting != nil && p.early[change.Address] {
		// From now on, nothing else is done there before this system runs.
		machine.awaits.Store(waiting)
	}
	return nil
}

// settleAction gives its values to an action that was deferred.
func (p *Plan) settleAction(change *Change) error {
	current, err := p.evaluate()
	if err != nil {
		return err
	}
	declared, diags := actionTargets(current)
	t, err := settled(declared, diags, change.Address)
	if err != nil {
		return err
	}
	if change.at.machine == nil {
		if err := p.arrive(current, change, t); err != nil {
			return err
		}
	}
	at, err := p.place(t.host, t.declared.Type, t.declared.Privileged.True())
	if err != nil {
		return err
	}
	change.Desired, change.at, change.rollback, change.onDelete = t.object, at, rollbackOf(t), t.declared.OnDelete.True()
	return nil
}

func settled(declared []target, diags hcl.Diagnostics, address string) (target, error) {
	if diags.HasErrors() {
		return target{}, withoutPosition(diags)
	}
	i := slices.IndexFunc(declared, func(t target) bool { return t.address() == address })
	if i < 0 || !declared[i].known {
		return target{}, errors.New("it depends on a value that is still unknown")
	}
	return declared[i], nil
}
