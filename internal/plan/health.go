// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/transport"
)

// A health check is an action that any change of its machine triggers. It is done once all
// the machines of the wave are changed, and the next wave waits for it. As any other action,
// the state keeps that it is still to be done until it succeeds.

// checksHealth tells whether a change is a health check.
func (c *Change) checksHealth() bool {
	return c.operation != nil && c.operation.Type == resource.HealthCheckType
}

func (t target) checksHealth() bool {
	return t.action != nil && t.action.Type == resource.HealthCheckType
}

// checkHealth refuses the settings that a health check does not have.
func checkHealth(t target) hcl.Diagnostics {
	if !t.checksHealth() {
		return nil
	}
	problem := ""
	switch {
	case t.declared.DependsOn != nil:
		problem = "A health check has no triggered_by: any change of its machine triggers it."
	case !t.declared.Rollback.IsNull():
		problem = "A health check has no rollback: it changes nothing."
	case !t.declared.OnDelete.IsKnown() || t.declared.OnDelete.True():
		problem = "A health check has no on_delete: a removal triggers it as any other change of its machine."
	default:
		return nil
	}
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Invalid health check", Detail: problem, Subject: t.declared.Range.Ptr()}}
}

// refuseAfterHealth refuses what is declared after a health check, which comes after all
// that changes.
func refuseAfterHealth(configuration *config.Config) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, address := range configuration.Order {
		declared := configuration.Resources[address]
		for _, needed := range declared.Dependencies {
			if one := configuration.Actions[needed]; one != nil && one.Type == resource.HealthCheckType {
				diags = append(diags, failure("Invalid health check", fmt.Errorf("%s cannot come after %s, which is done once all is changed: use a resource \"check\" to wait for something", address, needed), declared.Range.Ptr()))
			}
		}
	}
	return diags
}

// separateHealth returns the health checks apart from the other actions.
func separateHealth(actions []target) (others, checks []target) {
	for _, t := range actions {
		if t.checksHealth() {
			checks = append(checks, t)
		} else {
			others = append(others, t)
		}
	}
	return others, checks
}

// asksForHealth tells whether a change may have an effect on what a health check looks at.
func (c *Change) asksForHealth() bool {
	if c.object != nil || c.checksHealth() {
		return false
	}
	switch c.Action {
	case Create, Update, Replace, Delete, Run:
		return true
	}
	return false
}

// waitForHealth tries a health check until it succeeds, or until its tries or its time are
// over. An interruption ends it between two tries: it stays to be done.
func (p *Plan) waitForHealth(change *Change) error {
	tries := resource.HealthCheck{}.Tries(change.Desired.Attributes)
	var interrupted <-chan struct{}
	if p.engine != nil {
		interrupted = p.engine.group.Interrupted()
	}
	started := time.Now()
	for done := 1; ; done++ {
		// Whatever is left, a try has a second.
		left := max(tries.Limit-time.Since(started), time.Second)
		arguments := maps.Clone(change.Desired.Attributes)
		arguments["timeout"] = strconv.Itoa(int((left + time.Second - 1) / time.Second))
		_, err := change.at.do(agent.Request{Operation: agent.Run, Object: &resource.Object{Attributes: arguments}})
		var unreachable *transport.Unreachable
		if err == nil || errors.As(err, &unreachable) {
			return err
		}
		if done == tries.Count || time.Since(started)+tries.Delay >= tries.Limit {
			return fmt.Errorf("the machine is not well after %d tries in %d seconds: %w", done, int(time.Since(started).Round(time.Second)/time.Second), err)
		}
		select {
		case <-time.After(tries.Delay):
		case <-interrupted:
			return errWaited
		}
	}
}

// showHealth tells when a health check is done.
func (c *Change) showHealth(text *strings.Builder) {
	text.WriteString("  after the changes, and before the next wave\n")
	if c.pending && len(c.causes)+len(c.removals) == 0 {
		text.WriteString("  still to do since the last apply\n")
	}
	if c.Desired == nil {
		return
	}
	tries := resource.HealthCheck{}.Tries(c.Desired.Attributes)
	most := ""
	if tries.Count > 0 {
		most = fmt.Sprintf(", at most %d times", tries.Count)
	}
	fmt.Fprintf(text, "  tried every %s for %s%s\n", tries.Delay, tries.Limit, most)
	showValue(text, "command", c.Desired.Attributes["command"])
}

// healthChecks returns the addresses of the health checks that the plan does.
func (p *Plan) healthChecks() []string {
	var list []string
	for _, change := range p.Changes {
		if change.checksHealth() && change.Action == Run {
			list = append(list, change.Address)
		}
	}
	return list
}

// blocksOf returns the addresses of the blocks of some instances.
func blocksOf(addresses []string) []string {
	var blocks []string
	for _, address := range addresses {
		if strings.HasSuffix(address, "]") {
			if name, _, ok := strings.Cut(address[strings.LastIndex(address, "action."):], "["); ok {
				address = address[:strings.LastIndex(address, "action.")] + name
			}
		}
		if !slices.Contains(blocks, address) {
			blocks = append(blocks, address)
		}
	}
	return blocks
}
