// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
)

// checkRollback checks that a change that asks for it can be undone.
func checkRollback(t target) hcl.Diagnostics {
	if t.declared.Rollback.IsNull() {
		return nil
	}
	problem := ""
	switch {
	case t.action == nil && !resource.Restorable(t.declared.Type):
		problem = fmt.Sprintf("A %s cannot be put back as it was: it has no rollback.", t.declared.Type)
	case t.host.Local:
		problem = "A machine that is not reached over SSH has no rollback: no change can cut the access to it."
	default:
		return nil
	}
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid rollback", Detail: problem, Subject: t.declared.Range.Ptr()}}
}

// rollbackOf returns the number of seconds after which a change is undone, 0
// when it never is.
func rollbackOf(t target) int {
	if t.declared.Rollback.IsNull() || !t.declared.Rollback.IsKnown() {
		return 0
	}
	seconds, _ := t.declared.Rollback.AsBigFloat().Int64()
	return int(seconds)
}

// restore returns the request that puts an object back as it was found, or
// removes it when there was none.
func (p place) restore(key string, found *resource.Object, options map[string]string) agent.Request {
	if found == nil {
		return agent.Request{Operation: agent.Delete, Type: p.typeName, Key: key, Options: options}
	}
	return agent.Request{Operation: agent.Write, Type: p.typeName, Object: found}
}

// undoOf returns the requests that undo the change of a resource.
func (c *Change) undoOf(found *resource.Object) []agent.Request {
	if !resource.Restorable(c.at.typeName) {
		return nil
	}
	requests := []agent.Request{c.at.restore(c.Desired.Attributes[c.kind.Key()], found, c.Desired.Options)}
	if c.Previous != nil && c.before.host.Endpoint() == c.at.host.Endpoint() {
		requests = append(requests, c.before.restore("", c.Previous, nil))
	}
	return requests
}

// undoOfAction returns the requests that undo the changes that triggered an
// action, the last one first, then does it again.
func (p *Plan) undoOfAction(change *Change) []agent.Request {
	var requests []agent.Request
	for _, other := range slices.Backward(p.Changes) {
		if slices.Contains(change.operation.Triggers, other.Address) && other.at.host.Endpoint() == change.at.host.Endpoint() {
			requests = append(requests, other.undo...)
		}
	}
	if len(requests) == 0 {
		return nil
	}
	return append(requests, agent.Request{Operation: agent.Run, Type: change.at.typeName, Object: change.Desired})
}

// protect makes a change that may cut the access to the machine. The machine
// undoes it when it fails, or when no new connection comes in time.
func (m *machines) protect(at place, seconds int, undo []agent.Request, change func() error) error {
	if seconds == 0 || len(undo) == 0 {
		return change()
	}
	started, err := at.do(agent.Request{Operation: agent.Protect, Undo: undo, Seconds: seconds})
	if err != nil {
		return err
	}
	guard := started.Attributes["guard"]
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	if err := change(); err != nil {
		if _, undoErr := at.do(agent.Request{Operation: agent.Undo, Key: guard}); undoErr != nil {
			return errors.Join(err, fmt.Errorf("the change could not be undone at once: %w", undoErr))
		}
		if !time.Now().Before(deadline) {
			// The answer only came once the machine had undone it.
			return fmt.Errorf("the machine did not answer in %d seconds: the change was undone", seconds)
		}
		return fmt.Errorf("%w: the change was undone", err)
	}
	if err = m.until(deadline, at, agent.Request{Operation: agent.Confirm, Key: guard}); err == nil {
		return nil
	}
	lost := fmt.Errorf("no new connection to the machine in %d seconds: %w", seconds, err)
	if err := m.until(time.Now().Add(m.patience), at, agent.Request{Operation: agent.Undo, Key: guard}); err != nil {
		return errors.Join(lost, fmt.Errorf("cannot tell whether the change was undone: %w", err))
	}
	return errors.Join(lost, errors.New("the change was undone, and the machine can be reached"))
}

// until sends a request through new connections until one succeeds, or until
// a time.
func (m *machines) until(deadline time.Time, at place, request agent.Request) error {
	for {
		err := m.again(at, request)
		if err == nil || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(min(time.Second, time.Until(deadline)))
	}
}

// again sends a request through a new connection.
func (m *machines) again(at place, request agent.Request) error {
	host := at.host
	host.Fresh = true
	machine, err := m.connect(host)
	if err != nil {
		return err
	}
	request.Privileged = at.privileged
	_, err = machine.Do(request)
	return errors.Join(err, machine.Close())
}
